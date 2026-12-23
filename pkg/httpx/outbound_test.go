package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOutboundPolicy(t *testing.T) {
	for _, value := range []string{"127.0.0.1", "10.0.0.1", "192.168.2.1", "172.31.0.1", "::1", "::ffff:127.0.0.1", "fd00::1", "169.254.1.1", "100.64.10.1", "0.0.0.0", "224.0.0.1", "::"} {
		if publicAddress(netip.MustParseAddr(value)) {
			t.Errorf("permitted reserved address %s", value)
		}
	}
	for _, value := range []string{"8.8.8.8", "1.1.1.1", "2606:4700::1111"} {
		if !publicAddress(netip.MustParseAddr(value)) {
			t.Errorf("denied public address %s", value)
		}
	}
	ctx := context.Background()
	for _, value := range []string{"file:///etc/test", "https://secret@example.org/file", "https://localhost/test#secret", "https://%zz?token=secret"} {
		if _, err := OutboundURL(ctx, value, true); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("invalid URL error: %v", err)
		}
	}
	var calls atomic.Int32
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(204) }))
	defer local.Close()
	if _, err := OutboundURL(ctx, local.URL, false); !errors.Is(err, ErrPrivateAddress) {
		t.Fatalf("private URL: %v", err)
	}
	client := &http.Client{Transport: OutboundTransport(false)}
	if _, err := client.Get(local.URL); !errors.Is(err, ErrPrivateAddress) {
		t.Fatalf("dial policy: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("blocked HTTP request reached the server")
	}
	client.Transport = OutboundTransport(true)
	defer client.CloseIdleConnections()
	res, err := client.Get(local.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if calls.Load() != 1 {
		t.Fatal("development override did not work")
	}
}
