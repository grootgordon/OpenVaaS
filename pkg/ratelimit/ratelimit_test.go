package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/redisx"
)

func TestMemoryBucket(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	now := time.Now()
	m.now = func() time.Time { return now }
	limit := Limit{QPS: 2, Burst: 3}

	for i := 0; i < 3; i++ {
		if retry, ok, err := m.Allow(ctx, "k", limit); err != nil || !ok || retry != 0 {
			t.Fatalf("call %d: retry %v, allowed %v, err %v", i, retry, ok, err)
		}
	}
	retry, ok, _ := m.Allow(ctx, "k", limit)
	if ok || retry != time.Second {
		t.Fatalf("4th call: allowed %v, retry %v; want throttled with a 1s retry (0.5s rounds up)", ok, retry)
	}
	// Other buckets are independent.
	if _, ok, _ := m.Allow(ctx, "other", limit); !ok {
		t.Error("another bucket must not be affected")
	}
	// Half a second buys one token at 2 QPS.
	now = now.Add(500 * time.Millisecond)
	if _, ok, _ := m.Allow(ctx, "k", limit); !ok {
		t.Error("a refilled token must be available")
	}
	if _, ok, _ := m.Allow(ctx, "k", limit); ok {
		t.Error("the bucket must be empty again")
	}
	// Refill never exceeds the burst.
	now = now.Add(time.Hour)
	for i := 0; i < 3; i++ {
		if _, ok, _ := m.Allow(ctx, "k", limit); !ok {
			t.Fatalf("call %d after a long pause must be allowed", i)
		}
	}
	if _, ok, _ := m.Allow(ctx, "k", limit); ok {
		t.Error("the burst must cap the refill")
	}
	// An unusable limit disables the bucket instead of blocking everything.
	if _, ok, _ := m.Allow(ctx, "k", Limit{}); !ok {
		t.Error("a zero limit must not throttle")
	}
}

func TestRedisBucket(t *testing.T) {
	addr := testenv.RedisAddr()
	if addr == "" {
		t.Skip("OPENVAAS_TEST_REDIS_ADDR is not set; run scripts/test-redis.sh")
	}
	ctx := context.Background()
	client, err := redisx.Open(redisx.Config{Addr: addr, Password: testenv.RedisPassword()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	prefix := fmt.Sprintf("openvaas:test:rl:%d:", time.Now().UnixNano())
	r := NewRedis(client, prefix)
	limit := Limit{QPS: 4, Burst: 3}

	for i := 0; i < 3; i++ {
		if retry, ok, err := r.Allow(ctx, "k", limit); err != nil || !ok || retry != 0 {
			t.Fatalf("call %d: retry %v, allowed %v, err %v", i, retry, ok, err)
		}
	}
	retry, ok, err := r.Allow(ctx, "k", limit)
	if err != nil || ok || retry != time.Second {
		t.Fatalf("4th call: allowed %v, retry %v, err %v", ok, retry, err)
	}
	// A second limiter (another API replica) sees the same bucket.
	r2 := NewRedis(client, prefix)
	if _, ok, _ := r2.Allow(ctx, "k", limit); ok {
		t.Error("a second replica must share the exhausted bucket")
	}
	// 300 ms at 4 QPS is more than one token.
	time.Sleep(300 * time.Millisecond)
	if _, ok, _ := r.Allow(ctx, "k", limit); !ok {
		t.Error("a refilled token must be available")
	}
	if _, ok, _ := r.Allow(ctx, "other", limit); !ok {
		t.Error("another bucket must not be affected")
	}
}

type failingLimiter struct{ err error }

func (f failingLimiter) Allow(context.Context, string, Limit) (time.Duration, bool, error) {
	return 0, false, f.err
}

func TestGate(t *testing.T) {
	ctx := context.Background()
	g := &Gate{
		Limiter: NewMemory(),
		User:    Limit{QPS: 1, Burst: 2},
		Service: Limit{QPS: 1, Burst: 5},
		Actions: map[string]Limit{"SubmitJobs": {QPS: 1, Burst: 1}},
	}

	// Tenant tier: two calls, then throttled.
	for i := 0; i < 2; i++ {
		if _, ok := g.Allow(ctx, 1001, "ak-tenant", openapi.RoleUser, "ListJobs"); !ok {
			t.Fatalf("tenant call %d must be allowed", i)
		}
	}
	if _, ok := g.Allow(ctx, 1001, "ak-tenant", openapi.RoleUser, "ListJobs"); ok {
		t.Error("the third call must be throttled")
	}
	// Another tenant has its own quota.
	if _, ok := g.Allow(ctx, 1002, "ak-other", openapi.RoleUser, "ListJobs"); !ok {
		t.Error("another tenant must not be throttled")
	}
	// The service account's tier is separate: VOD is not blocked by the
	// tenant's exhausted quota, and it does not spend it.
	if _, ok := g.Allow(ctx, 1001, "ak-service", openapi.RoleService, "ListJobs"); !ok {
		t.Error("the service account must have its own quota")
	}
	// Per action override.
	if _, ok := g.Allow(ctx, 1001, "ak-tenant", openapi.RoleUser, "SubmitJobs"); !ok {
		t.Error("first SubmitJobs must be allowed")
	}
	if _, ok := g.Allow(ctx, 1001, "ak-tenant", openapi.RoleUser, "SubmitJobs"); ok {
		t.Error("second SubmitJobs must be throttled by the override")
	}
	// Root is not limited.
	for i := 0; i < 50; i++ {
		if _, ok := g.Allow(ctx, 1, "root", openapi.RoleRoot, "ListJobs"); !ok {
			t.Fatal("root must not be throttled")
		}
	}
	// An unreachable limiter fails open and reports the error.
	boom := errors.New("redis unreachable")
	var seen error
	g.Limiter = failingLimiter{err: boom}
	g.OnError = func(err error) { seen = err }
	if _, ok := g.Allow(ctx, 1001, "ak-tenant", openapi.RoleUser, "ListJobs"); !ok {
		t.Error("a limiter failure must not block the call")
	}
	if !errors.Is(seen, boom) {
		t.Errorf("OnError got %v", seen)
	}
	// No limiter configured: unlimited.
	g.Limiter = nil
	if _, ok := g.Allow(ctx, 1001, "ak-tenant", openapi.RoleUser, "ListJobs"); !ok {
		t.Error("without a limiter every call is allowed")
	}
}
