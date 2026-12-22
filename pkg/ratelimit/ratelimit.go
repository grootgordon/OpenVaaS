// Package ratelimit implements the token bucket that limits OpenAPI calls
// per tenant and action (DESIGN-PLATFORM.md 4.2). One algorithm, two
// backends: an in-process bucket for single instance deployments and a
// Redis bucket for several API replicas. The Redis bucket is one key per
// bucket, evaluated atomically by a Lua script, so it works unchanged on a
// cluster.
package ratelimit

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/redis/go-redis/v9"
)

// Limit is a token bucket: QPS tokens are added per second, up to Burst.
type Limit struct {
	QPS   float64 `yaml:"qps"`
	Burst float64 `yaml:"burst"`
}

func (l Limit) valid() bool { return l.QPS > 0 && l.Burst >= 1 }

// Limiter holds one bucket per key.
type Limiter interface {
	// Allow takes one token from the bucket named by key. When the bucket
	// is empty it reports how long the caller should wait before retrying.
	Allow(ctx context.Context, key string, limit Limit) (retryAfter time.Duration, allowed bool, err error)
}

// retryAfter is the wait until one token is available, in whole seconds
// (the Retry-After header has no fractions).
func retryAfter(tokens float64, limit Limit) time.Duration {
	wait := (1 - tokens) / limit.QPS
	d := time.Duration(math.Ceil(wait)) * time.Second
	if d < time.Second {
		d = time.Second
	}
	return d
}

// ---------------------------------------------------------------- memory

// Memory keeps the buckets in the process. It is the limiter of the
// all-in-one process and of single instance deployments.
type Memory struct {
	mu      sync.Mutex
	buckets map[string]*memoryBucket
	now     func() time.Time
	calls   int
}

type memoryBucket struct {
	tokens float64
	last   time.Time
	limit  Limit
}

func NewMemory() *Memory {
	return &Memory{buckets: map[string]*memoryBucket{}, now: time.Now}
}

func (m *Memory) Allow(_ context.Context, key string, limit Limit) (time.Duration, bool, error) {
	if !limit.valid() {
		return 0, true, nil
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.buckets[key]
	if b == nil || b.limit != limit {
		b = &memoryBucket{tokens: limit.Burst, last: now, limit: limit}
		m.buckets[key] = b
	} else if d := now.Sub(b.last).Seconds(); d > 0 {
		b.tokens = math.Min(limit.Burst, b.tokens+d*limit.QPS)
		b.last = now
	}
	m.sweep(now)
	if b.tokens >= 1 {
		b.tokens--
		return 0, true, nil
	}
	return retryAfter(b.tokens, limit), false, nil
}

// sweep drops buckets nobody used for a long time.
func (m *Memory) sweep(now time.Time) {
	m.calls++
	if m.calls%1024 != 0 {
		return
	}
	for k, b := range m.buckets {
		if now.Sub(b.last) > 10*time.Minute {
			delete(m.buckets, k)
		}
	}
}

// ---------------------------------------------------------------- redis

// Redis keeps the buckets in Redis: one hash per bucket, updated by a Lua
// script so that several API replicas share one consistent view. Server
// time is used, so replicas with skewed clocks still agree.
type Redis struct {
	c      redis.UniversalClient
	prefix string
	script *redis.Script
}

func NewRedis(c redis.UniversalClient, prefix string) *Redis {
	if prefix == "" {
		prefix = "openvaas:ratelimit:"
	}
	return &Redis{c: c, prefix: prefix, script: redis.NewScript(bucketScript)}
}

const bucketScript = `
local rate = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local state = redis.call('HMGET', KEYS[1], 'tokens', 'ts')
local tokens = tonumber(state[1])
local ts = tonumber(state[2])
if tokens == nil or ts == nil then
  tokens = burst
  ts = now
else
  tokens = math.min(burst, tokens + math.max(0, now - ts) * rate / 1000)
end
local allowed = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
end
redis.call('HMSET', KEYS[1], 'tokens', tokens, 'ts', now)
redis.call('PEXPIRE', KEYS[1], math.ceil(burst / rate * 1000) + 1000)
return {allowed, tostring(tokens)}
`

func (r *Redis) Allow(ctx context.Context, key string, limit Limit) (time.Duration, bool, error) {
	if !limit.valid() {
		return 0, true, nil
	}
	res, err := r.script.Run(ctx, r.c, []string{r.prefix + key}, limit.QPS, limit.Burst).Slice()
	if err != nil {
		return 0, false, err
	}
	if len(res) != 2 {
		return 0, false, fmt.Errorf("ratelimit: unexpected script result %v", res)
	}
	if n, ok := res[0].(int64); ok && n == 1 {
		return 0, true, nil
	}
	tokens, _ := strconv.ParseFloat(fmt.Sprint(res[1]), 64)
	return retryAfter(tokens, limit), false, nil
}

// ---------------------------------------------------------------- gate

// Gate turns a caller's identity into a bucket and a limit.
//
//   - tenants are limited per tenant and action;
//   - service accounts (VOD calling MPS) have their own tier and do not
//     spend the tenant's quota;
//   - root is not limited.
type Gate struct {
	Limiter Limiter
	User    Limit
	Service Limit
	// Actions overrides the user limit for single actions.
	Actions map[string]Limit
	// OnError is called when the limiter itself fails. The call is then
	// allowed: an unreachable limiter must not take the API down.
	OnError func(error)
}

func (g *Gate) Allow(ctx context.Context, tenantID int64, accessKeyID string, role openapi.Role, action string) (time.Duration, bool) {
	var key string
	var limit Limit
	switch role {
	case openapi.RoleRoot:
		return 0, true
	case openapi.RoleService:
		key = "svc:" + accessKeyID + ":" + action
		limit = g.Service
	default:
		key = fmt.Sprintf("u:%d:%s", tenantID, action)
		limit = g.User
		if o, ok := g.Actions[action]; ok {
			limit = o
		}
	}
	if g.Limiter == nil || !limit.valid() {
		return 0, true
	}
	retry, allowed, err := g.Limiter.Allow(ctx, key, limit)
	if err != nil {
		if g.OnError != nil {
			g.OnError(err)
		}
		return 0, true
	}
	return retry, allowed
}
