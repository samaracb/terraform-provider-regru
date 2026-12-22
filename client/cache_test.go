package client

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testZone = "integration.invalid"

func mockClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := NewClient("test", "test")
	c.BaseURL = server.URL
	return c
}

func reply(w http.ResponseWriter, zone, content string) {
	fmt.Fprintf(w, `{"result":"success","answer":{"domains":[{"dname":%q,"result":"success","rrs":[{"rectype":"TXT","subname":"value","content":%q}]}]}}`, zone, content)
}

func TestIndependentClientsAndExpiry(t *testing.T) {
	var reads atomic.Int32
	a := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, testZone, fmt.Sprint(reads.Add(1)))
	})
	b := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, testZone, "other")
	})
	check := func(c *Client, want string) {
		data, err := c.GetRecordsWithCache(testZone)
		if err != nil || !strings.Contains(string(data), `"content":"`+want+`"`) {
			t.Errorf("expected %q, got %s (%v)", want, data, err)
		}
	}
	check(a, "1")
	check(b, "other")
	check(a, "1")
	a.zone(testZone).expires = time.Now().Add(-time.Second)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			check(a, "2")
		}()
	}
	wg.Wait()
	a.ClearZoneCache()
	check(a, "3")
}

// Pause an in-flight read before it returns the old snapshot. A writer must
// not complete until that snapshot can no longer repopulate the cache.
func TestSlowReadAndConcurrentWrite(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var saved atomic.Bool
	c := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zone/add_txt" {
			saved.Store(true)
			fmt.Fprint(w, `{"result":"success"}`)
			return
		}
		zone := r.FormValue("dname")
		if zone == testZone && !saved.Load() {
			close(started)
			<-release
			reply(w, zone, "old")
			return
		}
		reply(w, zone, "new")
	})
	readDone := make(chan error, 1)
	go func() {
		_, err := c.GetRecordsWithCache(testZone)
		readDone <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("first request did not reach the API")
	}
	writeDone := make(chan error, 1)
	go func() {
		_, err := c.AddRecord("TXT", testZone, "value", "new", nil)
		writeDone <- err
	}()
	other := make(chan error, 1)
	go func() {
		_, err := c.GetRecordsWithCache("other.invalid")
		other <- err
	}()
	select {
	case err := <-other:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("unrelated zone blocked")
	}
	select {
	case err := <-writeDone:
		close(release)
		t.Fatalf("write overtook a pending read: %v", err)
	case <-time.After(250 * time.Millisecond):
		close(release)
	}
	if err := <-readDone; err != nil {
		t.Fatal(err)
	}
	if err := <-writeDone; err != nil {
		t.Fatal(err)
	}
	data, err := c.GetRecordsWithCache(testZone)
	if err != nil || !strings.Contains(string(data), `"new"`) {
		t.Fatalf("stale zone after write: %s (%v)", data, err)
	}
}

func TestRejectIncompleteZone(t *testing.T) {
	for _, body := range []string{
		`{}`,
		`{"result":"success","answer":{"domains":[{"result":"success","dname":"integration.invalid"}]}}`,
		`{"result":"success","answer":{"domains":[{"result":"success","dname":"another.invalid","rrs":[]}]}}`,
		`{"result":"success","answer":{"domains":[{"result":"error","error_code":"DOMAIN_NOT_FOUND","rrs":[]}]}}`,
	} {
		var count atomic.Int32
		c := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
			if count.Add(1) == 1 {
				fmt.Fprint(w, body)
				return
			}
			reply(w, testZone, "ok")
		})
		if _, err := c.GetRecordsWithCache(testZone); err == nil {
			t.Errorf("accepted incomplete zone %s", body)
		}
		if _, err := c.GetRecordsWithCache(testZone); err != nil {
			t.Errorf("did not recover: %v", err)
		}
	}
}
