package vod

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

func TestMPSClientForUserSignsConcurrentCalls(t *testing.T) {
	const keyID, secret = "vod-service", "test-secret"
	userByBucket := map[string]string{"vod-first": "1001", "vod-second": "1002"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse MPS request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		params := r.PostForm
		if got := params.Get("Action"); got != "CreateBucket" {
			t.Errorf("action = %q, want CreateBucket", got)
		}
		if got := params.Get("AccessKeyId"); got != keyID {
			t.Errorf("access key ID = %q, want %q", got, keyID)
		}
		bucket := params.Get("Bucket")
		if got, want := params.Get("TenantId"), userByBucket[bucket]; want == "" || got != want {
			t.Errorf("tenant ID for bucket %q = %q, want %q", bucket, got, want)
		}
		if !openapi.VerifySignature(r.Method, params, secret, params.Get("Signature")) {
			t.Error("MPS signature did not verify with the delegated tenant ID")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	client := NewMPSClient(MPSConfig{Endpoint: server.URL, AccessKeyID: keyID, AccessKeySecret: secret}, nil)
	for _, test := range []struct {
		bucket string
		client mpsUserClient
	}{
		{bucket: "vod-first", client: client.ForUser(1001)},
		{bucket: "vod-second", client: client.ForUser(1002)},
	} {
		t.Run(test.bucket, func(t *testing.T) {
			t.Parallel()
			if err := test.client.CreateBucket(t.Context(), test.bucket, ""); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMPSClientForUserRequiresIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("MPS request was sent without a valid delegated user")
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)
	client := NewMPSClient(MPSConfig{Endpoint: server.URL}, nil)
	for _, test := range []struct {
		userID int64
		code   string
	}{
		{userID: 0, code: "MissingParameter"},
		{userID: -1, code: "InvalidParameter"},
	} {
		if err := client.ForUser(test.userID).CreateBucket(t.Context(), "vod-invalid", ""); !openapi.IsCode(err, test.code) {
			t.Errorf("CreateBucket for user %d returned %v, want %s", test.userID, err, test.code)
		}
	}
}
