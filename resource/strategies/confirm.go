package strategies

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"

	"terraform-provider-regru/resource/base"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// confirmRRSet checks the exact set from the API, independent of ordering.
// A refresh may legitimately report an absent record. After a successful
// write, however, an absent or partial set must be reported as an error.
func confirmRRSet(c base.CachedClientInterface, d *schema.ResourceData, kind string, deleting bool) error {
	zone, name := d.Get("zone").(string), d.Get("name").(string)
	raw, err := c.GetRecords(zone)
	var result base.DNSZoneResponse
	if err == nil {
		err = json.Unmarshal(raw, &result)
	}
	if err != nil {
		c.InvalidateZoneCache(zone)
		return fmt.Errorf("cannot confirm %s %s/%s after write: %w", kind, zone, name, err)
	}

	type value struct {
		content  string
		priority int
	}
	normalize := func(content string, priority int) value {
		switch kind {
		case "MX":
			return value{strings.ToLower(strings.TrimSuffix(content, ".")), priority}
		case "AAAA":
			if addr, err := netip.ParseAddr(content); err == nil {
				content = addr.String()
			}
		}
		return value{content, 0}
	}

	diff := make(map[value]int)
	if !deleting {
		if kind == "MX" {
			for _, block := range d.Get("record").([]interface{}) {
				m := block.(map[string]interface{})
				for _, server := range m["servers"].([]interface{}) {
					diff[normalize(server.(string), m["priority"].(int))]++
				}
			}
		} else {
			for _, item := range d.Get("records").([]interface{}) {
				diff[normalize(item.(string), 0)]++
			}
		}
	}
	for _, domain := range result.Answer.Domains {
		for _, rr := range domain.Rrs {
			if rr.Subname == name && rr.Rectype == kind {
				diff[normalize(rr.Content, rr.Prio)]--
			}
		}
	}
	for _, count := range diff {
		if count != 0 {
			c.InvalidateZoneCache(zone)
			return fmt.Errorf("cannot confirm %s %s/%s after write: unexpected record set, check the zone before retrying", kind, zone, name)
		}
	}
	return nil
}
