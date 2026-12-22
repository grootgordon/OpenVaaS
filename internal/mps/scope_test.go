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

func TestDelegatedUserScope(t *testing.T) {
	e := newTestMPS(t)
	service := e.newServiceClient(t)
	_, otherID := e.newTenant(t, "other")

	e.do(t, service, "ListBuckets", map[string]any{"TenantId": e.tenant})
	for _, params := range []map[string]any{
		{"UserId": e.tenant},
		{"TenantId": e.tenant},
		{"UserId": e.tenant, "TenantId": e.tenant},
	} {
		e.do(t, e.root, "ListBuckets", params)
	}
	for _, tc := range []struct {
		name   string
		client *openapi.Client
		params map[string]any
		code   string
	}{
		{"service missing", service, nil, "MissingParameter"},
		{"service empty", service, map[string]any{"TenantId": ""}, "InvalidParameter"},
		{"service negative", service, map[string]any{"TenantId": -1}, "InvalidParameter"},
		{"service malformed", service, map[string]any{"TenantId": "id"}, "InvalidParameter"},
		{"service zero", service, map[string]any{"TenantId": 0}, "InvalidParameter"},
		{"service user id", service, map[string]any{"UserId": e.tenant}, "InvalidParameter"},
		{"service unknown", service, map[string]any{"TenantId": 999999999}, "EntityNotExists.User"},
		{"service account target", service, map[string]any{"TenantId": 2}, "Forbidden"},
		{"root missing", e.root, nil, "MissingParameter"},
		{"root conflict", e.root, map[string]any{"UserId": e.tenant, "TenantId": otherID}, "InvalidParameter"},
		{"root duplicate", e.root, map[string]any{"UserId": e.tenant, "userid": otherID}, "InvalidParameter"},
		{"root nested", e.root, map[string]any{"UserId": e.tenant, "UserId.1": otherID}, "InvalidParameter"},
		{"root unknown", e.root, map[string]any{"UserId": 999999999}, "EntityNotExists.User"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := e.doErr(t, tc.client, "ListBuckets", tc.params); !openapi.IsCode(err, tc.code) {
				t.Errorf("ListBuckets = %v, want %s", err, tc.code)
			}
		})
	}
	e.do(t, e.root, "UpdateUser", map[string]any{"UserId": otherID, "Status": "Disabled"})
	if err := e.doErr(t, service, "ListBuckets", map[string]any{"TenantId": otherID}); !openapi.IsCode(err, "Forbidden.UserAccountDisabled") {
		t.Errorf("service delegated to a disabled user: %v", err)
	}
	if err := e.doErr(t, e.root, "ListBuckets", map[string]any{"UserId": otherID}); !openapi.IsCode(err, "Forbidden.UserAccountDisabled") {
		t.Errorf("root delegated to a disabled user: %v", err)
	}
}

func TestServiceAccountPermissions(t *testing.T) {
	e := newTestMPS(t)
	vod := e.serviceClient()
	service := e.newServiceClient(t)

	e.do(t, vod, "CreateBucket", map[string]any{"TenantId": e.tenant, "Bucket": "vod-platform"})
	e.do(t, vod, "QueryJobList", map[string]any{"TenantId": e.tenant, "JobIds": "missing"})
	for _, action := range []string{"ListBuckets", "DeleteBucket", "DescribeOperationLogs"} {
		if err := e.doErr(t, vod, action, map[string]any{"TenantId": e.tenant, "Bucket": "vod-platform"}); !openapi.IsCode(err, "Forbidden") {
			t.Errorf("VOD service account %s = %v", action, err)
		}
	}
	for _, client := range []*openapi.Client{service, vod} {
		for _, action := range []string{"CreateAccessKey", "ListAccessKeys", "UpdateAccessKey", "DeleteAccessKey"} {
			if err := e.doErr(t, client, action, map[string]any{"TenantId": e.tenant}); !openapi.IsCode(err, "Forbidden") {
				t.Errorf("service account %s = %v", action, err)
			}
		}
	}

	e.do(t, e.root, "UpdateUser", map[string]any{"UserId": 2, "NewUserName": "renamed-vod-service"})
	rotated := e.do(t, e.root, "CreateAccessKey", map[string]any{"UserId": 2})["AccessKey"].(map[string]any)
	rotatedClient := openapi.NewClient(e.ts.URL, rotated["AccessKeyId"].(string), rotated["AccessKeySecret"].(string), APIVersion)
	if err := e.doErr(t, rotatedClient, "ListBuckets", map[string]any{"TenantId": e.tenant}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("renamed VOD account with a new key can bypass action limits: %v", err)
	}
}

func TestAccessKeyManagementTarget(t *testing.T) {
	e := newTestMPS(t)
	_, otherID := e.newTenant(t, "other")
	key := e.do(t, e.client, "CreateAccessKey", map[string]any{
		"UserId": otherID, "TenantId": otherID,
	})["AccessKey"].(map[string]any)
	if key["UserId"] != float64(e.tenant) {
		t.Fatalf("regular user created another user's key: %v", key)
	}
	targetID := key["AccessKeyId"].(string)
	target := openapi.NewClient(e.ts.URL, targetID, key["AccessKeySecret"].(string), APIVersion)
	e.do(t, target, "ListBuckets", nil)
	if err := e.doErr(t, e.client, "DeleteAccessKey", nil); !openapi.IsCode(err, "MissingParameter") {
		t.Errorf("deleting without TargetAccessKeyId = %v", err)
	}
	if err := e.doErr(t, e.root, "ListAccessKeys", map[string]any{"TenantId": e.tenant}); !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("root used TenantId for key management: %v", err)
	}
	e.do(t, e.root, "UpdateAccessKey", map[string]any{"UserId": e.tenant, "TargetAccessKeyId": targetID, "Status": "Disabled"})
	if err := e.doErr(t, target, "ListBuckets", nil); !openapi.IsCode(err, "InvalidAccessKeyId.Disabled") {
		t.Errorf("target key was not disabled: %v", err)
	}
	e.do(t, e.client, "ListBuckets", nil)
	e.do(t, e.client, "DeleteAccessKey", map[string]any{"TargetAccessKeyId": targetID, "UserId": otherID})
	if err := e.doErr(t, target, "ListBuckets", nil); !openapi.IsCode(err, "InvalidAccessKeyId.NotFound") {
		t.Errorf("target key was not deleted: %v", err)
	}
}
