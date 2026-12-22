package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"terraform-provider-regru/client"
	"terraform-provider-regru/resource/base"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

const zone = "integration.invalid"

type testAPI struct {
	mu            sync.Mutex
	records       []base.DNSRecord
	writes, reads int
	failWrite     int
	hideWrite     bool
}

func (api *testAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("subdomain") == "slow" {
		time.Sleep(250 * time.Millisecond)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if r.URL.Path == "/zone/get_resource_records" && r.FormValue("dname") == zone {
		api.reads++
		records := api.records
		if api.hideWrite && len(records) > 0 {
			records = records[:len(records)-1]
			api.hideWrite = false
		}
		fmt.Fprintf(w, `{"result":"success","answer":{"domains":[{"dname":%q,"result":"success","rrs":`, zone)
		json.NewEncoder(w).Encode(records)
		fmt.Fprint(w, `}]}}`)
		return
	}
	if r.FormValue("domain_name") != zone {
		http.Error(w, "unknown zone", 400)
		return
	}
	api.writes++
	if api.writes == api.failWrite {
		fmt.Fprint(w, `{"result":"success","answer":{"domains":[{"result":"error","error_code":"FAILED"}]}}`)
		return
	}
	priority, _ := strconv.Atoi(r.FormValue("priority"))
	record := base.DNSRecord{Subname: r.FormValue("subdomain"), Prio: priority}
	switch r.URL.Path {
	case "/zone/add_alias":
		record.Rectype, record.Content = "A", r.FormValue("ipaddr")
	case "/zone/add_aaaa":
		record.Rectype, record.Content = "AAAA", r.FormValue("ipaddr")
	case "/zone/add_txt":
		record.Rectype, record.Content = "TXT", r.FormValue("text")
	case "/zone/add_mx":
		record.Rectype, record.Content = "MX", r.FormValue("mail_server")
	case "/zone/remove_record":
		record.Rectype, record.Content = r.FormValue("record_type"), r.FormValue("content")
		for i, rr := range api.records {
			if rr == record {
				api.records = append(api.records[:i], api.records[i+1:]...)
				fmt.Fprint(w, `{"result":"success"}`)
				return
			}
		}
		http.Error(w, "record missing", 400)
		return
	default:
		http.NotFound(w, r)
		return
	}
	api.records = append(api.records, record)
	fmt.Fprint(w, `{"result":"success"}`)
}

func setup(t *testing.T, api *testAPI) (*schema.Provider, *client.Client) {
	t.Helper()
	api.records = []base.DNSRecord{}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	p := Provider()
	c, err := p.ConfigureFunc(schema.TestResourceDataRaw(t, p.Schema, map[string]any{"username": "fixture", "password": "fixture"}))
	if err != nil {
		t.Fatal(err)
	}
	meta := c.(*client.Client)
	meta.BaseURL = server.URL
	if _, err := meta.GetRecordsWithCache(zone); err != nil {
		t.Fatal(err)
	}
	return p, meta
}

func config(kind, name string, values ...string) map[string]any {
	cfg := map[string]any{"zone": zone, "name": name}
	var records []any
	for _, v := range values {
		records = append(records, v)
	}
	if kind == "mx" {
		cfg["record"] = []any{map[string]any{"priority": 10, "servers": records}}
	} else {
		cfg["records"] = records
	}
	return cfg
}

// Exercise the same schema and lifecycle callbacks as Terraform. All four
// record types share one client and one zone, including their cached reads.
func TestMixedRecordLifecycle(t *testing.T) {
	api := new(testAPI)
	p, c := setup(t, api)
	for _, test := range []struct{ kind, initial, changed string }{
		{"a", "192.0.2.1", "192.0.2.2"},
		{"aaaa", "2001:db8::1", "2001:db8::2"},
		{"txt", "initial", "updated"},
		{"mx", "mx1.integration.invalid", "mx2.integration.invalid"},
	} {
		t.Run(test.kind, func(t *testing.T) {
			t.Parallel()
			name := test.kind
			if test.kind == "txt" {
				name = "slow"
			}
			res := p.ResourcesMap["regru_dns_"+test.kind+"_record"]
			ctx := context.Background()
			var state *terraform.InstanceState
			for _, value := range []string{test.initial, test.changed} {
				cfg := terraform.NewResourceConfigRaw(config(test.kind, name, value))
				diff, err := res.Diff(ctx, state, cfg, c)
				if err != nil || diff == nil {
					t.Fatalf("missing diff: %v", err)
				}
				next, diags := res.Apply(ctx, state, diff, c)
				if diags.HasError() || next == nil || next.ID != zone+"/"+name {
					t.Fatalf("apply: %v, %v", next, diags)
				}
				state = next
				d := res.Data(state)
				if err := res.Read(d, c); err != nil || d.Id() != state.ID {
					t.Fatalf("read: %v, ID %s", err, d.Id())
				}
				diff, err = res.Diff(ctx, d.State(), cfg, c)
				if err != nil || !diff.Empty() {
					t.Fatalf("nonempty plan after refresh: %v %v", diff, err)
				}
			}
			imported := res.Data(nil)
			imported.SetId(state.ID)
			if _, err := res.Importer.State(imported, c); err != nil || imported.Id() != state.ID {
				t.Fatalf("import: %v", err)
			}
			next, diags := res.Apply(ctx, state, &terraform.InstanceDiff{Destroy: true}, c)
			if diags.HasError() || next != nil {
				t.Fatalf("delete: %v, %v", next, diags)
			}
		})
	}
	t.Cleanup(func() {
		api.mu.Lock()
		defer api.mu.Unlock()
		if len(api.records) != 0 || api.writes != 16 || api.reads < 13 {
			t.Errorf("remaining records: %d, writes: %d, reads: %d", len(api.records), api.writes, api.reads)
		}
	})
}

func TestMultipleCreates(t *testing.T) {
	api := new(testAPI)
	p, c := setup(t, api)
	res := p.ResourcesMap["regru_dns_a_record"]
	for _, name := range []string{"go", "sdr-link", "*.dev"} {
		d := schema.TestResourceDataRaw(t, res.Schema, config("a", name, "192.0.2.1"))
		if err := res.Create(d, c); err != nil || d.Id() != zone+"/"+name {
			t.Fatalf("create %s: %v, ID %q", name, err, d.Id())
		}
	}
}

func TestUnconfirmedWrite(t *testing.T) {
	for name, api := range map[string]*testAPI{
		"second value rejected":         {failWrite: 2},
		"readback omitted second value": {hideWrite: true},
	} {
		t.Run(name, func(t *testing.T) {
			p, c := setup(t, api)
			res := p.ResourcesMap["regru_dns_a_record"]
			d := schema.TestResourceDataRaw(t, res.Schema, config("a", "app", "192.0.2.1", "192.0.2.2"))
			err := res.Create(d, c)
			if err == nil || !strings.Contains(err.Error(), "confirm") || d.Id() != "" {
				t.Fatalf("partial create: %v, ID %q", err, d.Id())
			}
			// A fresh import must see all values actually accepted by the API.
			got := res.Data(nil)
			got.SetId(zone + "/app")
			if _, err := res.Importer.State(got, c); err != nil {
				t.Fatal(err)
			}
			want := 2
			if api.failWrite != 0 {
				want = 1
			}
			if values := got.Get("records").([]any); len(values) != want {
				t.Fatalf("imported %v, want %d records", values, want)
			}
		})
	}
}
