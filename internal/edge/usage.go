package edge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

// UsageRecord is one per-domain per-hour counter bucket. NodeID
// identifies the edge node that served the traffic; it is set by the
// openresty manager and omitted by the single node embedded engine.
type UsageRecord struct {
	TenantID     int64  `json:"TenantId,omitempty"`
	DomainName   string `json:"DomainName"`
	HourTs       int64  `json:"HourTs"`
	TrafficBytes int64  `json:"TrafficBytes"`
	Requests     int64  `json:"Requests"`
	HitBytes     int64  `json:"HitBytes"`
	NodeID       string `json:"NodeId,omitempty"`
}

// addDelta adds a batch of requests to a bucket. The openresty data
// plane reports cumulative counters; the manager subtracts the previous
// poll and hands the difference over here.
func (u *usageTracker) addDelta(tenantID int64, domain string, hour int64, requests, traffic, hit int64) {
	if domain == "" || requests == 0 {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	key := usageKey(tenantID, domain, hour)
	b, ok := u.buckets[key]
	if !ok {
		b = &usageBucket{rec: UsageRecord{TenantID: tenantID, DomainName: domain, HourTs: hour}}
		u.buckets[key] = b
	}
	b.rec.Requests += requests
	b.rec.TrafficBytes += traffic
	b.rec.HitBytes += hit
	b.dirty = true
}

type usageBucket struct {
	rec      UsageRecord
	reported UsageRecord // value at the last successful report
	dirty    bool
}

// usageTracker keeps cumulative per-domain per-hour counters. Values are
// absolute, so re-sending a bucket is safe; a bucket is dirty until the
// control plane has acknowledged its current value.
type usageTracker struct {
	path string

	mu      sync.Mutex
	buckets map[string]*usageBucket
}

func newUsageTracker(path string) *usageTracker {
	u := &usageTracker{path: path, buckets: map[string]*usageBucket{}}
	u.load()
	return u
}

func usageKey(tenantID int64, domain string, hour int64) string {
	return strconv.FormatInt(tenantID, 10) + "\x00" + domain + "\x00" + strconv.FormatInt(hour, 10)
}

func (u *usageTracker) add(tenantID int64, domain string, now time.Time, traffic, hit int64) {
	if domain == "" {
		return
	}
	hour := now.UTC().Truncate(time.Hour).Unix()
	u.mu.Lock()
	defer u.mu.Unlock()
	key := usageKey(tenantID, domain, hour)
	b, ok := u.buckets[key]
	if !ok {
		b = &usageBucket{rec: UsageRecord{TenantID: tenantID, DomainName: domain, HourTs: hour}}
		u.buckets[key] = b
	}
	b.rec.Requests++
	b.rec.TrafficBytes += traffic
	b.rec.HitBytes += hit
	b.dirty = true
}

// pending returns every bucket that changed since the last successful
// report.
func (u *usageTracker) pending() []UsageRecord {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]UsageRecord, 0, len(u.buckets))
	for _, b := range u.buckets {
		if b.dirty {
			out = append(out, b.rec)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].HourTs != out[j].HourTs {
			return out[i].HourTs < out[j].HourTs
		}
		return out[i].DomainName < out[j].DomainName
	})
	return out
}

// markReported records the acknowledged values; buckets that grew in the
// meantime stay dirty.
func (u *usageTracker) markReported(recs []UsageRecord) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, r := range recs {
		b, ok := u.buckets[usageKey(r.TenantID, r.DomainName, r.HourTs)]
		if !ok {
			continue
		}
		b.reported = r
		b.dirty = b.rec != b.reported
	}
}

func (u *usageTracker) load() {
	raw, err := os.ReadFile(u.path)
	if err != nil {
		return
	}
	var recs []UsageRecord
	if err := json.Unmarshal(raw, &recs); err != nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, r := range recs {
		if r.DomainName == "" {
			continue
		}
		u.buckets[usageKey(r.TenantID, r.DomainName, r.HourTs)] = &usageBucket{rec: r, dirty: true}
	}
}

// save persists the counters. Buckets older than keep are dropped.
func (u *usageTracker) save(now time.Time) error {
	cutoff := now.UTC().Add(-48 * time.Hour).Truncate(time.Hour).Unix()
	u.mu.Lock()
	recs := make([]UsageRecord, 0, len(u.buckets))
	for key, b := range u.buckets {
		if b.rec.HourTs < cutoff {
			delete(u.buckets, key)
			continue
		}
		recs = append(recs, b.rec)
	}
	u.mu.Unlock()
	sort.Slice(recs, func(i, j int) bool {
		if recs[i].HourTs != recs[j].HourTs {
			return recs[i].HourTs < recs[j].HourTs
		}
		return recs[i].DomainName < recs[j].DomainName
	})
	raw, err := json.Marshal(recs)
	if err != nil {
		return err
	}
	return writeFileAtomic(u.path, raw, 0o600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, perm); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
