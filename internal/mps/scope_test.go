package mps

import (
	"testing"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// TestAccessKeyScopes: a readonly key may query, not change anything
// (DESIGN-PLATFORM.md 4.1).
func TestAccessKeyScopes(t *testing.T) {
	e := newTestMPS(t)

	created := e.do(t, e.client, "CreateAccessKey", map[string]any{"Name": "reporting", "Scope": "readonly"})
	ak := created["AccessKey"].(map[string]any)
	if ak["Scope"] != "readonly" || ak["Name"] != "reporting" {
		t.Fatalf("created key = %v", ak)
	}
	ro := openapi.NewClient(e.ts.URL, ak["AccessKeyId"].(string), ak["AccessKeySecret"].(string), APIVersion)

	// Query actions are allowed.
	e.do(t, ro, "ListBuckets", nil)
	e.do(t, ro, "ListJobs", nil)
	// A query that finds nothing answers NotFound: it got past the scope
	// check and reached the handler.
	if err := e.doErr(t, ro, "QueryJob", map[string]any{"JobId": "does-not-exist"}); !openapi.IsCode(err, "InvalidJobId.NotFound") {
		t.Errorf("readonly QueryJob = %v", err)
	}

	// Everything else is refused.
	for _, action := range []string{"SubmitMediaInfoJob", "CancelJob", "AddPipeline", "DeleteBucket", "CreateAccessKey"} {
		err := e.doErr(t, ro, action, map[string]any{"Bucket": e.bucket, "JobId": "x", "Name": "x", "AccessKeyId": "x"})
		if !openapi.IsCode(err, "Forbidden") {
			t.Errorf("readonly key calling %s = %v, want Forbidden", action, err)
		}
	}

	// The key's attributes are visible to its owner.
	keys := e.do(t, e.client, "ListAccessKeys", nil)["AccessKeys"].([]any)
	var found map[string]any
	for _, k := range keys {
		if k.(map[string]any)["AccessKeyId"] == ak["AccessKeyId"] {
			found = k.(map[string]any)
		}
	}
	if found == nil || found["Scope"] != "readonly" || found["Name"] != "reporting" || found["LastUsedTime"] == nil {
		t.Errorf("listed key = %v", found)
	}

	// An unknown scope is rejected.
	if err := e.doErr(t, e.client, "CreateAccessKey", map[string]any{"Scope": "admin"}); !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("unknown scope = %v", err)
	}
	// A full key is the default.
	plain := e.do(t, e.client, "CreateAccessKey", nil)["AccessKey"].(map[string]any)
	if plain["Scope"] != "full" {
		t.Errorf("default scope = %v", plain["Scope"])
	}
}
