package openapi

import (
	"context"
	"sync"
	"time"
)

// NonceStore rejects replayed signature nonces.
type NonceStore interface {
	// CheckAndSet records the nonce and reports whether it was already used.
	CheckAndSet(ctx context.Context, nonce string, ttl time.Duration) (used bool, err error)
}

// MemoryNonceStore is an in-process nonce store. It is enough for a single
// instance; a multi-instance deployment should back this with Redis.
type MemoryNonceStore struct {
	mu      sync.Mutex
	seen    map[string]time.Time
	now     func() time.Time
	lastGC  time.Time
	gcEvery time.Duration
}

func NewMemoryNonceStore() *MemoryNonceStore {
	return &MemoryNonceStore{seen: map[string]time.Time{}, now: time.Now, gcEvery: time.Minute}
}

func (s *MemoryNonceStore) CheckAndSet(_ context.Context, nonce string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if now.Sub(s.lastGC) >= s.gcEvery {
		for k, exp := range s.seen {
			if !exp.After(now) {
				delete(s.seen, k)
			}
		}
		s.lastGC = now
	}
	if exp, ok := s.seen[nonce]; ok && exp.After(now) {
		return true, nil
	}
	s.seen[nonce] = now.Add(ttl)
	return false, nil
}
