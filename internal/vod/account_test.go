package vod

import (
	"testing"

	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// Provision an account through MPS, create its media in VOD, then rotate
// credentials through both APIs. No business call needs an account ID.
func TestSharedAccountKeyRotation(t *testing.T) {
	e := newTestVOD(t)
	mpsRoot := openapi.NewClient(e.mpsClient.Endpoint, rootAK, rootSK, mps.APIVersion)
	created := e.do(t, mpsRoot, "CreateUser", map[string]any{"UserName": "media-owner"})
	clients := func(key map[string]any) (*openapi.Client, *openapi.Client) {
		ak, sk := str(key["AccessKeyId"]), str(key["AccessKeySecret"])
		return openapi.NewClient(e.baseURL, ak, sk, APIVersion), openapi.NewClient(e.mpsClient.Endpoint, ak, sk, mps.APIVersion)
	}
	oldVOD, oldMPS := clients(obj(created["AccessKey"]))
	ticket := e.do(t, oldVOD, "CreateUploadVideo", map[string]any{"FileName": "account.mp4"})
	query := map[string]any{"VideoId": ticket["VideoId"]}
	buckets := arr(e.do(t, oldMPS, "ListBuckets", nil)["BucketList"])
	if len(buckets) != 1 {
		t.Fatalf("expected the VOD bucket, got %d buckets", len(buckets))
	}
	next := e.do(t, oldMPS, "CreateAccessKey", map[string]any{"Name": "replacement"})
	newVOD, newMPS := clients(obj(next["AccessKey"]))
	e.do(t, newVOD, "UpdateAccessKey", map[string]any{"TargetAccessKeyId": oldVOD.AccessKeyID, "Status": "Disabled"})
	for client, action := range map[*openapi.Client]string{oldVOD: "ListVideos", oldMPS: "ListBuckets"} {
		if err := e.doErr(t, client, action, nil); !openapi.IsCode(err, "InvalidAccessKeyId.Disabled") {
			t.Errorf("%s still accepts old key: %v", action, err)
		}
	}
	e.do(t, newMPS, "DeleteAccessKey", map[string]any{"TargetAccessKeyId": oldVOD.AccessKeyID})
	if video := obj(e.do(t, newVOD, "GetVideoInfo", query)["Video"]); video["VideoId"] != ticket["VideoId"] {
		t.Error("video ownership changed after key rotation")
	}
	if after := arr(e.do(t, newMPS, "ListBuckets", nil)["BucketList"]); len(after) != 1 || obj(after[0])["Bucket"] != obj(buckets[0])["Bucket"] {
		t.Error("bucket ownership changed after key rotation")
	}
	// The other account cannot claim the owner's resources by naming it.
	query["UserId"] = obj(created["User"])["UserId"]
	query["TenantId"] = query["UserId"]
	if err := e.doErr(t, e.client, "GetVideoInfo", query); !openapi.IsCode(err, "InvalidVideo.NotFound") {
		t.Errorf("cross-account query: %v", err)
	}
}
