package openapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestSignDocumentedVector uses the example request from the Alibaba Cloud
// V1 signature documentation. The expected string-to-sign is the documented
// one; the signature was cross-checked with an independent HMAC-SHA1
// implementation (Python hmac) over that string.
func TestSignDocumentedVector(t *testing.T) {
	params := url.Values{
		"AccessKeyId":      {"44CF9590006BF252F707"},
		"Action":           {"DescribeRegions"},
		"Format":           {"XML"},
		"SignatureMethod":  {"HMAC-SHA1"},
		"SignatureNonce":   {"3ee8c1b8-83d3-44af-a94f-4e0ad82fd6cf"},
		"SignatureVersion": {"1.0"},
		"Timestamp":        {"2016-02-23T12:46:24Z"},
		"Version":          {"2014-05-26"},
	}
	want := "GET&%2F&AccessKeyId%3D44CF9590006BF252F707%26Action%3DDescribeRegions%26Format%3DXML%26SignatureMethod%3DHMAC-SHA1%26SignatureNonce%3D3ee8c1b8-83d3-44af-a94f-4e0ad82fd6cf%26SignatureVersion%3D1.0%26Timestamp%3D2016-02-23T12%253A46%253A24Z%26Version%3D2014-05-26"
	if got := StringToSign("GET", params); got != want {
		t.Fatalf("StringToSign mismatch\n got: %s\nwant: %s", got, want)
	}
	if got := Sign("GET", params, "OtxrzxIsfpFjA7SwPzILwy8Bw21TLhquhboDYROV"); got != "MBEu+rq7ThUs8+02a9mZNnzyyCM=" {
		t.Fatalf("Sign = %q, want MBEu+rq7ThUs8+02a9mZNnzyyCM=", got)
	}
}

func TestPercentEncode(t *testing.T) {
	cases := map[string]string{
		"a b":   "a%20b",
		"a*b":   "a%2Ab",
		"a~b":   "a~b",
		"a/b":   "a%2Fb",
		"a:b":   "a%3Ab",
		"a+b":   "a%2Bb",
		"a=b&c": "a%3Db%26c",
	}
	for in, want := range cases {
		if got := PercentEncode(in); got != want {
			t.Errorf("PercentEncode(%q) = %q, want %q", in, got, want)
		}
	}
}

type staticAuth struct {
	ak     string
	secret string
	p      Principal
}

func (a staticAuth) LookupAccessKey(_ context.Context, ak string) (Principal, string, error) {
	if ak != a.ak {
		return Principal{}, "", ErrInvalidAccessKeyID()
	}
	return a.p, a.secret, nil
}

type echoIn struct {
	Title    string    `json:"Title" validate:"required"`
	Count    int       `json:"Count"`
	Enabled  bool      `json:"Enabled"`
	Tags     []string  `json:"Tags"`
	Outputs  []outIn   `json:"Outputs"`
	Template string    `json:"Template"`
	When     time.Time `json:"When"`
}

type outIn struct {
	TemplateID   int64  `json:"TemplateId"`
	OutputObject string `json:"OutputObject"`
}

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	srv := NewServer("test", "2020-01-01", staticAuth{ak: "AK", secret: "SK", p: Principal{TenantID: 7, Role: RoleUser, AccessKeyID: "AK", Status: "Active"}})
	srv.Now = func() time.Time { return time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC) }
	srv.Register("Echo", AuthUser, "echo", func(_ context.Context, req *Request) (any, error) {
		var in echoIn
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		return map[string]any{"TenantId": req.TenantID(), "Input": in}, nil
	})
	srv.Register("Boom", AuthUser, "boom", func(context.Context, *Request) (any, error) {
		return nil, InvalidParameter("bad %s", "thing")
	})
	srv.Register("RootOnly", AuthRoot, "root", func(context.Context, *Request) (any, error) {
		return map[string]any{"ok": true}, nil
	})
	srv.Register("Open", AuthNone, "open", func(context.Context, *Request) (any, error) {
		return map[string]any{"ok": true}, nil
	})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return srv, ts
}

func TestServerSignatureFlow(t *testing.T) {
	_, ts := newTestServer(t)
	c := NewClient(ts.URL, "AK", "SK", "2020-01-01")
	c.Now = func() time.Time { return time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC) }

	var out struct {
		RequestID string `json:"RequestId"`
		TenantID  int64  `json:"TenantId"`
		Input     echoIn `json:"Input"`
	}
	err := c.DoInto(context.Background(), "Echo", map[string]any{
		"Title":   "hello",
		"Count":   3,
		"Enabled": true,
		"Tags":    []string{"a", "b"},
		"Outputs": []outIn{{TemplateID: 11, OutputObject: "out/a.mp4"}, {TemplateID: 12, OutputObject: "out/b.mp4"}},
		"When":    time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC),
	}, &out)
	if err != nil {
		t.Fatalf("Echo: %v", err)
	}
	if out.RequestID == "" {
		t.Error("missing RequestId")
	}
	if out.TenantID != 7 {
		t.Errorf("TenantId = %d, want 7", out.TenantID)
	}
	if out.Input.Title != "hello" || out.Input.Count != 3 || !out.Input.Enabled || len(out.Input.Tags) != 2 {
		t.Errorf("unexpected input: %+v", out.Input)
	}
	if len(out.Input.Outputs) != 2 || out.Input.Outputs[1].TemplateID != 12 || out.Input.Outputs[1].OutputObject != "out/b.mp4" {
		t.Errorf("unexpected outputs: %+v", out.Input.Outputs)
	}
	if !out.Input.When.Equal(time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)) {
		t.Errorf("unexpected time: %v", out.Input.When)
	}
}

func TestServerErrors(t *testing.T) {
	_, ts := newTestServer(t)
	now := func() time.Time { return time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC) }

	post := func(c *Client, action string, params map[string]any) (int, map[string]any, error) {
		values, err := c.BuildParams(action, params)
		if err != nil {
			return 0, nil, err
		}
		resp, err := http.PostForm(ts.URL, values)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body, nil
	}

	c := NewClient(ts.URL, "AK", "SK", "2020-01-01")
	c.Now = now

	// Missing required parameter.
	status, body, _ := post(c, "Echo", map[string]any{})
	if status != 400 || body["Code"] != "MissingParameter" {
		t.Errorf("missing param: status=%d body=%v", status, body)
	}

	// Handler error.
	status, body, _ = post(c, "Boom", nil)
	if status != 400 || body["Code"] != "InvalidParameter" || !strings.Contains(body["Message"].(string), "bad thing") {
		t.Errorf("handler error: status=%d body=%v", status, body)
	}

	// Unknown action.
	status, body, _ = post(c, "Nope", nil)
	if status != 404 || body["Code"] != "InvalidAction.NotFound" {
		t.Errorf("unknown action: status=%d body=%v", status, body)
	}

	// Root-only action for a regular user.
	status, body, _ = post(c, "RootOnly", nil)
	if status != 403 || body["Code"] != "Forbidden" {
		t.Errorf("root only: status=%d body=%v", status, body)
	}

	// Unknown access key.
	bad := NewClient(ts.URL, "NOPE", "SK", "2020-01-01")
	bad.Now = now
	status, body, _ = post(bad, "Echo", map[string]any{"Title": "x"})
	if status != 404 || body["Code"] != "InvalidAccessKeyId.NotFound" {
		t.Errorf("bad ak: status=%d body=%v", status, body)
	}

	// Wrong secret.
	bad = NewClient(ts.URL, "AK", "WRONG", "2020-01-01")
	bad.Now = now
	status, body, _ = post(bad, "Echo", map[string]any{"Title": "x"})
	if status != 400 || body["Code"] != "SignatureDoesNotMatch" {
		t.Errorf("bad signature: status=%d body=%v", status, body)
	}

	// Expired timestamp.
	old := NewClient(ts.URL, "AK", "SK", "2020-01-01")
	old.Now = func() time.Time { return time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC) }
	status, body, _ = post(old, "Echo", map[string]any{"Title": "x"})
	if status != 400 || body["Code"] != "InvalidTimeStamp.Expired" {
		t.Errorf("expired: status=%d body=%v", status, body)
	}

	// Replay of a nonce.
	values, _ := c.BuildParams("Echo", map[string]any{"Title": "x"})
	resp, err := http.PostForm(ts.URL, values)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("first call status %d", resp.StatusCode)
	}
	resp, err = http.PostForm(ts.URL, values)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var replay map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&replay)
	if resp.StatusCode != 400 || replay["Code"] != "SignatureNonceUsed" {
		t.Errorf("replay: status=%d body=%v", resp.StatusCode, replay)
	}
}

func TestClientReturnsServerError(t *testing.T) {
	_, ts := newTestServer(t)
	c := NewClient(ts.URL, "AK", "SK", "2020-01-01")
	c.Now = func() time.Time { return time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC) }
	_, err := c.Do(context.Background(), "Boom", nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != "InvalidParameter" || e.HTTPStatus != 400 {
		t.Fatalf("expected InvalidParameter error, got %v", err)
	}
	if !IsCode(err, "InvalidParameter") {
		t.Error("IsCode failed")
	}
}

func TestBindJSONAndDotted(t *testing.T) {
	req := &Request{Params: url.Values{
		"Action":                 {"X"},
		"Outputs.1.TemplateId":   {"5"},
		"Outputs.2.TemplateId":   {"6"},
		"Outputs.2.OutputObject": {"b.mp4"},
		"Template":               {`{"Container":{"Format":"mp4"},"Video":{"Codec":"H.264","Width":1280}}`},
	}}
	type tmpl struct {
		Container struct{ Format string } `json:"Container"`
		Video     struct {
			Codec string
			Width int
		} `json:"Video"`
	}
	var in struct {
		Outputs  []outIn `json:"Outputs"`
		Template tmpl    `json:"Template"`
	}
	if err := req.Bind(&in); err != nil {
		t.Fatalf("Bind: %v", err)
	}
	if len(in.Outputs) != 2 || in.Outputs[0].TemplateID != 5 || in.Outputs[1].OutputObject != "b.mp4" {
		t.Errorf("outputs = %+v", in.Outputs)
	}
	if in.Template.Container.Format != "mp4" || in.Template.Video.Width != 1280 {
		t.Errorf("template = %+v", in.Template)
	}

	// A malformed JSON string must be rejected.
	req.Params.Set("Template", "{not json")
	if err := req.Bind(&in); err == nil {
		t.Error("expected error for malformed JSON")
	}

	// Conflicting scalar and sub-parameter.
	req.Params = url.Values{"Outputs": {"x"}, "Outputs.1.TemplateId": {"1"}}
	if err := req.Bind(&in); err == nil {
		t.Error("expected conflict error")
	}
}

func TestStringsAccessor(t *testing.T) {
	req := &Request{Params: url.Values{"Formats.3": {"flv"}, "Formats.1": {"mp4"}, "Formats.2": {"hls"}, "Action": {"X"}}}
	// Repeated to catch ordering that depends on map iteration.
	for i := 0; i < 50; i++ {
		got, err := req.Strings("Formats")
		if err != nil || len(got) != 3 || got[0] != "mp4" || got[1] != "hls" || got[2] != "flv" {
			t.Fatalf("Strings = %v, %v", got, err)
		}
	}
	req.Params = url.Values{"Formats": {`["mp4","hls"]`}}
	got, err := req.Strings("Formats")
	if err != nil || len(got) != 2 {
		t.Fatalf("Strings json = %v, %v", got, err)
	}
}
