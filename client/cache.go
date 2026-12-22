package client

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Hold this lock through the HTTP request. A slow read must never publish a
// pre-write snapshot after a write. Unrelated zones can proceed independently.
type zoneCache struct {
	mu      sync.Mutex
	data    []byte
	expires time.Time
}

func (c *Client) zone(name string) *zoneCache {
	key := strings.ToLower(strings.TrimSuffix(name, "."))
	entry, _ := c.zones.LoadOrStore(key, &zoneCache{})
	return entry.(*zoneCache)
}

func (c *Client) InvalidateZoneCache(name string) {
	z := c.zone(name)
	z.mu.Lock()
	defer z.mu.Unlock()
	z.data = nil
}

func (c *Client) ClearZoneCache() {
	// Keep the locks in place, even if a request is in flight.
	c.zones.Range(func(key, _ any) bool {
		c.InvalidateZoneCache(key.(string))
		return true
	})
}

func (c *Client) write(endpoint string, params url.Values) ([]byte, error) {
	z := c.zone(params.Get("domain_name"))
	z.mu.Lock()
	defer z.mu.Unlock()
	// Invalidate on every attempt. A failed request may already have changed
	// the zone, including when a later value in a multi-value record fails.
	z.data = nil
	data, err := c.doRequest(endpoint, params)
	if err != nil {
		return nil, fmt.Errorf("%s for %s/%s not confirmed, inspect the zone before retrying: %w", endpoint, params.Get("domain_name"), params.Get("subdomain"), err)
	}
	return data, nil
}

func (c *Client) GetRecordsWithCache(name string) ([]byte, error) {
	return c.records(name, false)
}

// GetRecords always refreshes from REG.RU. Use this for post-write checks.
func (c *Client) GetRecords(name string) ([]byte, error) {
	return c.records(name, true)
}

func (c *Client) records(name string, refresh bool) ([]byte, error) {
	z := c.zone(name)
	z.mu.Lock()
	defer z.mu.Unlock()
	if !refresh && z.data != nil && time.Now().Before(z.expires) {
		return z.data, nil
	}
	z.data = nil
	data, err := c.doRequest("zone/get_resource_records", url.Values{"dname": {name}})
	if err != nil {
		return nil, err
	}
	// A malformed or partial response must not make Terraform forget records.
	var response struct {
		Result string
		Answer struct {
			Domains []struct {
				Dname, Result string
				Rrs           []json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("cannot decode zone %s: %w", name, err)
	}
	domains := response.Answer.Domains
	if response.Result != "success" || len(domains) != 1 || domains[0].Result != "success" ||
		domains[0].Dname != name || domains[0].Rrs == nil {
		return nil, fmt.Errorf("incomplete response for zone %s", name)
	}
	z.data = data
	z.expires = time.Now().Add(30 * time.Second)
	return data, nil
}
