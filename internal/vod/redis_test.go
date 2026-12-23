package vod

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/identity"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/ratelimit"
)

func TestVODSharedRequestState(t *testing.T) {
	addr := testenv.RedisAddr()
	if addr == "" {
		t.Skip("run make test-redis")
	}
	cfg := DefaultConfig(t.TempDir())
	cfg.Bootstrap.DemoTenant.Enabled = false
	cfg.Security.Redis.Addr = addr
	cfg.RateLimit.User = ratelimit.Limit{QPS: 0.01, Burst: 1}

	start := func() (*Server, string) {
		s, err := New(cfg, testLogger())
		if err != nil {
			t.Fatal(err)
		}
		test := httptest.NewServer(s.Handler())
		t.Cleanup(func() { test.Close(); _ = s.Close() })
		return s, test.URL
	}
	one, first := start()
	two, second := start()
	ctx := context.Background()
	id, err := rand.Int(rand.Reader, big.NewInt(1<<40))
	if err != nil {
		t.Fatal(err)
	}
	user, err := one.ident.EnsureTenant(ctx, "shared", identity.RoleUser, 1001+id.Int64())
	if err != nil {
		t.Fatal(err)
	}
	if err := one.ident.EnsureAccessKey(ctx, user.ID, demoAK, demoSK); err != nil {
		t.Fatal(err)
	}
	client := openapi.NewClient(first, demoAK, demoSK, APIVersion)
	signed := func() url.Values {
		params, err := client.BuildParams("ListAccessKeys", nil)
		if err != nil {
			t.Fatal(err)
		}
		return params
	}
	check := func(endpoint string, params url.Values, status int, code string) {
		t.Helper()
		resp, err := http.PostForm(endpoint+"/", params)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var result struct{ Code string }
		if err = json.NewDecoder(resp.Body).Decode(&result); err != nil || resp.StatusCode != status || result.Code != code {
			t.Fatalf("got %d %q, want %d %q: %v", resp.StatusCode, result.Code, status, code, err)
		}
	}
	original := signed()
	check(first, original, 200, "")
	check(second, original, 400, "SignatureNonceUsed")
	check(second, signed(), 429, "Throttling")
	if err := two.redis.Close(); err != nil {
		t.Fatal(err)
	}
	check(second, signed(), 503, "ServiceUnavailable")
	resp, err := http.Get(second + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Errorf("health status = %d with required Redis offline", resp.StatusCode)
	}
}
