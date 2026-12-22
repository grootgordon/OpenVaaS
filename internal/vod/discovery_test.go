package vod

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// Exercise every documented user route against each real API. A request
// without credentials must fail before reaching a handler, even on aliases.
func TestPublishedAPI(t *testing.T) {
	e := newTestVOD(t)
	for _, c := range []*openapi.Client{e.client, e.mpsClient} {
		var catalog struct {
			Actions                  []struct{ Name, Scope string }
			OpenAPI, IdentityOpenAPI string
		}
		get := func(path string, out any) {
			t.Helper()
			resp, err := http.Get(c.Endpoint + path)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatalf("%s: HTTP %d", path, resp.StatusCode)
			}
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		get("/api/actions", &catalog)
		public := map[string]string{}
		for _, a := range catalog.Actions {
			if a.Name == "DescribeVodPlayerAccessKey" && a.Scope != "write" {
				t.Error("signing key advertised to readonly clients")
			}
			public[a.Name] = a.Scope
		}
		for _, path := range []string{catalog.OpenAPI, catalog.IdentityOpenAPI} {
			var spec struct {
				OpenAPI string
				Paths   map[string]struct {
					Post struct {
						OperationID string `json:"operationId"`
						Scope       string `json:"x-openvaas-scope"`
					}
				}
			}
			get(path, &spec)
			if spec.OpenAPI != "3.0.3" || len(spec.Paths) == 0 {
				t.Fatalf("bad spec %s", path)
			}
			for path, op := range spec.Paths {
				name := op.Post.OperationID
				if path != "/"+name || public[name] == "" || public[name] != op.Post.Scope {
					t.Fatalf("unregistered operation or scope mismatch: %s", path)
				}
				delete(public, name)
				resp, err := http.PostForm(c.Endpoint+path, url.Values{"Action": {name}})
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusBadRequest {
					t.Fatalf("unsigned %s: HTTP %d", path, resp.StatusCode)
				}
			}
		}
		if len(public) != 0 {
			t.Fatalf("missing public actions: %v", public)
		}
	}
	for _, test := range []struct {
		target, action string
		want           int
	}{
		{"ListVideos", "ListVideos", 200},
		{"ListAccessKeys", "ListAccessKeys", 200},
		{"ListUsers", "ListUsers", 403},
		{"ListVideos", "GetVodOverview", 400},
		{"NoSuchAction", "ListVideos", 404},
	} {
		params, err := e.client.BuildParams(test.action, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.PostForm(e.baseURL+"/"+test.target, params)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if test.want != 404 && resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("signed RPC response for %s is cacheable", test.target)
		}
		if resp.StatusCode != test.want {
			t.Errorf("POST /%s, action %s: got %d, want %d", test.target, test.action, resp.StatusCode, test.want)
		}
	}
	params, err := e.client.BuildParams("ListVideos", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, path := range []string{"/ListVideos", "/"} {
		resp, err := http.Post(e.baseURL+path, "application/x-www-form-urlencoded", strings.NewReader(params.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		var result struct{ Code string }
		err = json.NewDecoder(resp.Body).Decode(&result)
		resp.Body.Close()
		if err != nil || i == 0 && resp.StatusCode != 200 || i == 1 && result.Code != "SignatureNonceUsed" {
			t.Fatalf("aliases do not share replay protection: %s %d %s %v", path, resp.StatusCode, result.Code, err)
		}
	}
}
