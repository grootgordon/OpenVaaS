package edge

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	cacheDataSuffix = ".obj"
	cacheMetaSuffix = ".meta"
	cacheTempPrefix = ".tmp-"
)

// errTooLarge is returned when an object exceeds cache.max_object_bytes.
var errTooLarge = errors.New("edge: object too large to cache")

// errCacheGone means the index entry existed but its file could not be
// opened (evicted or purged in between); the caller should retry.
var errCacheGone = errors.New("edge: cached object is gone")

// cacheMeta is the persisted description of one cached object.
type cacheMeta struct {
	Key          string    `json:"key"`
	Domain       string    `json:"domain"`
	Path         string    `json:"path"`
	Query        string    `json:"query"`
	Size         int64     `json:"size"`
	ExpiresAt    time.Time `json:"expires_at"`
	ETag         string    `json:"etag"`
	ContentType  string    `json:"content_type"`
	LastModified time.Time `json:"last_modified"`
	LastAccess   time.Time `json:"last_access"`
}

type cacheEntry struct {
	meta cacheMeta
	elem *list.Element
}

type cacheState int

const (
	cacheNone cacheState = iota
	cacheFresh
	cacheStale
)

// Cache is a disk cache with an in-memory index and LRU eviction. Every
// object is one "<sha256>.obj" file plus a "<sha256>.meta" sidecar.
type Cache struct {
	dir            string
	maxBytes       int64
	maxObjectBytes int64

	mu      sync.Mutex
	entries map[string]*cacheEntry
	lru     *list.List // front = most recently used
	total   int64
	epochs  map[string]uint64 // per domain, bumped by purges
}

// newCache opens (and creates) the cache directory and rebuilds the index
// by scanning it.
func newCache(dir string, maxBytes, maxObjectBytes int64) (*Cache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("edge: cache dir: %w", err)
	}
	c := &Cache{
		dir:            dir,
		maxBytes:       maxBytes,
		maxObjectBytes: maxObjectBytes,
		entries:        map[string]*cacheEntry{},
		lru:            list.New(),
		epochs:         map[string]uint64{},
	}
	if err := c.scan(); err != nil {
		return nil, err
	}
	return c, nil
}

// scan rebuilds the index from disk and removes orphaned files.
func (c *Cache) scan() error {
	names, err := os.ReadDir(c.dir)
	if err != nil {
		return fmt.Errorf("edge: scan cache: %w", err)
	}
	metas := map[string]cacheMeta{}
	for _, de := range names {
		name := de.Name()
		if de.IsDir() {
			continue
		}
		switch {
		case strings.HasPrefix(name, cacheTempPrefix):
			_ = os.Remove(filepath.Join(c.dir, name))
		case strings.HasSuffix(name, cacheMetaSuffix):
			raw, err := os.ReadFile(filepath.Join(c.dir, name))
			if err != nil {
				continue
			}
			var m cacheMeta
			if err := json.Unmarshal(raw, &m); err != nil || m.Key == "" || m.Key+cacheMetaSuffix != name {
				_ = os.Remove(filepath.Join(c.dir, name))
				continue
			}
			st, err := os.Stat(c.dataPath(m.Key))
			if err != nil || st.Size() != m.Size {
				_ = os.Remove(filepath.Join(c.dir, name))
				continue
			}
			metas[m.Key] = m
		}
	}
	for _, de := range names {
		name := de.Name()
		if de.IsDir() || !strings.HasSuffix(name, cacheDataSuffix) {
			continue
		}
		key := strings.TrimSuffix(name, cacheDataSuffix)
		if _, ok := metas[key]; !ok {
			_ = os.Remove(filepath.Join(c.dir, name))
		}
	}
	// Oldest access first so that the LRU order is rebuilt.
	ordered := make([]cacheMeta, 0, len(metas))
	for _, m := range metas {
		ordered = append(ordered, m)
	}
	for i := 1; i < len(ordered); i++ {
		for j := i; j > 0 && ordered[j].LastAccess.Before(ordered[j-1].LastAccess); j-- {
			ordered[j], ordered[j-1] = ordered[j-1], ordered[j]
		}
	}
	for _, m := range ordered {
		e := &cacheEntry{meta: m}
		e.elem = c.lru.PushBack(e)
		c.entries[m.Key] = e
		c.total += m.Size
	}
	c.evictLocked()
	return nil
}

func (c *Cache) dataPath(key string) string { return filepath.Join(c.dir, key+cacheDataSuffix) }
func (c *Cache) metaPath(key string) string { return filepath.Join(c.dir, key+cacheMetaSuffix) }

// hashKey returns the file name stem for a cache key.
func hashKey(domain, path, query string) string {
	sum := sha256.Sum256([]byte(domain + "\n" + path + "\n" + query))
	return hex.EncodeToString(sum[:])
}

// lookup returns the entry for key and whether it is fresh at now. A hit
// refreshes the LRU position.
func (c *Cache) lookup(key string, now time.Time) (cacheMeta, cacheState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return cacheMeta{}, cacheNone
	}
	e.meta.LastAccess = now
	c.lru.MoveToFront(e.elem)
	if !now.Before(e.meta.ExpiresAt) {
		return e.meta, cacheStale
	}
	return e.meta, cacheFresh
}

// open returns the metadata and an open file for a cached object.
func (c *Cache) open(key string) (cacheMeta, *os.File, error) {
	c.mu.Lock()
	e, ok := c.entries[key]
	var m cacheMeta
	if ok {
		m = e.meta
	}
	c.mu.Unlock()
	if !ok {
		return cacheMeta{}, nil, errCacheGone
	}
	f, err := os.Open(c.dataPath(key))
	if err != nil {
		c.remove(key)
		return cacheMeta{}, nil, errCacheGone
	}
	return m, f, nil
}

// revalidate pushes the expiry of an entry forward after the origin
// confirmed it is unchanged.
func (c *Cache) revalidate(key string, expiresAt, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return
	}
	e.meta.ExpiresAt = expiresAt
	e.meta.LastAccess = now
	c.lru.MoveToFront(e.elem)
	c.writeMetaLocked(e.meta)
}

// epoch returns the purge generation of a domain. A fill that started at
// an older generation must not be stored.
func (c *Cache) epoch(domain string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.epochs[domain]
}

// store copies r into the cache. When the domain was purged while the
// object was being fetched, the body is kept in an unlisted temporary
// file instead and its path is returned so the caller can still serve it.
func (c *Cache) store(m cacheMeta, r io.Reader, epoch uint64) (cacheMeta, string, error) {
	tmp, err := os.CreateTemp(c.dir, cacheTempPrefix)
	if err != nil {
		return cacheMeta{}, "", err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	limit := c.maxObjectBytes + 1
	if c.maxBytes+1 < limit {
		limit = c.maxBytes + 1
	}
	n, err := io.Copy(tmp, io.LimitReader(r, limit))
	if err != nil {
		return cacheMeta{}, "", err
	}
	if n >= limit {
		return cacheMeta{}, "", errTooLarge
	}
	if err := tmp.Sync(); err != nil {
		return cacheMeta{}, "", err
	}
	if err := tmp.Close(); err != nil {
		return cacheMeta{}, "", err
	}
	m.Size = n
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epochs[m.Domain] != epoch {
		// Purged while the object was in flight: do not cache it.
		cleanup = false
		return m, tmpName, nil
	}
	if err := os.Rename(tmpName, c.dataPath(m.Key)); err != nil {
		return cacheMeta{}, "", err
	}
	cleanup = false
	if old, ok := c.entries[m.Key]; ok {
		c.total -= old.meta.Size
		c.lru.Remove(old.elem)
		delete(c.entries, m.Key)
	}
	e := &cacheEntry{meta: m}
	e.elem = c.lru.PushFront(e)
	c.entries[m.Key] = e
	c.total += m.Size
	c.writeMetaLocked(m)
	c.evictLocked()
	return m, "", nil
}

// writeMetaLocked persists a sidecar. Errors are not fatal: the index is
// authoritative while the process runs and the file is rebuilt on demand.
func (c *Cache) writeMetaLocked(m cacheMeta) {
	raw, err := json.Marshal(m)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(c.dir, cacheTempPrefix)
	if err != nil {
		return
	}
	name := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		_ = os.Remove(name)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return
	}
	if err := os.Rename(name, c.metaPath(m.Key)); err != nil {
		_ = os.Remove(name)
	}
}

func (c *Cache) remove(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removeLocked(key)
}

func (c *Cache) removeLocked(key string) {
	e, ok := c.entries[key]
	if !ok {
		return
	}
	c.total -= e.meta.Size
	c.lru.Remove(e.elem)
	delete(c.entries, key)
	_ = os.Remove(c.dataPath(key))
	_ = os.Remove(c.metaPath(key))
}

func (c *Cache) evictLocked() {
	for c.total > c.maxBytes {
		back := c.lru.Back()
		if back == nil {
			break
		}
		e := back.Value.(*cacheEntry)
		c.total -= e.meta.Size
		c.lru.Remove(back)
		delete(c.entries, e.meta.Key)
		_ = os.Remove(c.dataPath(e.meta.Key))
		_ = os.Remove(c.metaPath(e.meta.Key))
	}
}

// purgePath drops every entry of a domain whose path equals path (all
// query variants). It returns the number of entries removed.
func (c *Cache) purgePath(domain, path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epochs[domain]++
	n := 0
	for key, e := range c.entries {
		if e.meta.Domain == domain && e.meta.Path == path {
			c.removeLocked(key)
			n++
		}
	}
	return n
}

// purgePrefix drops every entry of a domain whose path starts with prefix.
func (c *Cache) purgePrefix(domain, prefix string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epochs[domain]++
	n := 0
	for key, e := range c.entries {
		if e.meta.Domain == domain && strings.HasPrefix(e.meta.Path, prefix) {
			c.removeLocked(key)
			n++
		}
	}
	return n
}

// purgeDomain drops every entry of a domain.
func (c *Cache) purgeDomain(domain string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epochs[domain]++
	n := 0
	for key, e := range c.entries {
		if e.meta.Domain == domain {
			c.removeLocked(key)
			n++
		}
	}
	return n
}

// bytes returns the total size of cached objects.
func (c *Cache) bytes() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total
}

// len returns the number of cached objects.
func (c *Cache) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
