package openvaas

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestRetryScope(t *testing.T) {
	for _, tc := range []struct {
		action, version, key string
		status, want         int
	}{
		{"GetVodOverview", VODVersion, "", 503, 2},
		{"SubmitMediaInfoJob", DefaultVersion, "stable", 502, 2},
		{"SubmitMediaInfoJob", DefaultVersion, "", 502, 1},
		{"SubmitSnapshotJob", VODVersion, "stable", 500, 1},
		{"CreateUploadVideo", VODVersion, "", 503, 1},
		{"CreateAccessKey", IdentityVersion, "", 503, 1},
		{"CreateUploadVideo", VODVersion, "", 429, 2},
		{"ListVideos", VODVersion, "", 307, 1},
	} {
		t.Run(tc.action, func(t *testing.T) {
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) > 1 {
					_, _ = w.Write([]byte("{}"))
					return
				}
				if tc.status == 307 {
					w.Header().Set("Location", "/redirected")
				}
				w.WriteHeader(tc.status)
			}))
			defer server.Close()
			cfg := Config{Endpoint: server.URL, Version: tc.version, MaxRetries: 1}
			c := NewClient(cfg)
			err := c.call(context.Background(), tc.action, struct {
				ClientRequestID string `json:"ClientRequestId"`
			}{tc.key}, nil)
			if hits.Load() != int32(tc.want) || (err == nil) != (tc.want == 2) {
				t.Fatalf("got %d requests and error %v, want %d", hits.Load(), err, tc.want)
			}
		})
	}
}
