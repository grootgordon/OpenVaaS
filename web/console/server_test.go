package console

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

type credentials struct {
	openapi.Principal
	secret string
}

func (c *credentials) LookupAccessKey(_ context.Context, key string) (openapi.Principal, string, error) {
	if key != c.AccessKeyID {
		return openapi.Principal{}, "", openapi.ErrInvalidAccessKeyID()
	}
	return c.Principal, c.secret, nil
}

func TestConsoleSession(t *testing.T) {
	auth := &credentials{openapi.Principal{AccessKeyID: "ak", Role: openapi.RoleUser, TenantID: 1001, Status: "Active"}, "test-secret"}
	api := openapi.NewServer("MPS", "test", auth)
	echo := func(_ context.Context, req *openapi.Request) (any, error) {
		return map[string]any{"Owner": req.TenantID(), "First": req.String("JobIds.1")}, nil
	}
	api.Register("ListJobs", openapi.AuthUser, "", echo)
	api.SetUserScope("ListJobs", openapi.UserScopeResource)
	api.Register("AddPipeline", openapi.AuthUser, "", echo)
	api.Register("ListAllJobs", openapi.AuthRoot, "", echo)
	api.Register("CreateBucket", openapi.AuthService, "", echo)
	mux := http.NewServeMux()
	Mount(mux, api)
	var cookie *http.Cookie
	send := func(op, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "https://console.example/console/api/"+op, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-OpenVaaS-Console", "1")
		if op == "cross" {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), auth.secret) {
			t.Fatalf("%s: status %d, response %s", op, w.Code, w.Body.String())
		}
		return w
	}
	login := func(status int) {
		t.Helper()
		w := send("login", `{"AccessKeyId":"ak","AccessKeySecret":"test-secret"}`, status)
		if status != 200 {
			return
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("missing session cookie")
		}
		cookie = cookies[0]
		if cookie.Value == "" || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/console/api/" || cookie.MaxAge != int(lifetime/time.Second) {
			t.Fatalf("insecure cookie: %v", cookie)
		}
	}
	send("session", "{}", 401)
	send("cross", "{}", 403)
	denied := send("login", `{"AccessKeyId":"ak","AccessKeySecret":"wrong"}`, 401)
	if !strings.Contains(denied.Body.String(), `"Reason":"invalidKey"`) || !strings.Contains(denied.Body.String(), `"Message":`) {
		t.Fatal("login error must include a translation key and a fallback message")
	}
	auth.Role = openapi.RoleService
	login(401)
	auth.Role = openapi.RoleUser
	login(200)
	send("session", "{}", 200)
	out := send("call", `{"Action":"ListJobs","Params":{"JobIds":["first","second"]}}`, 200)
	if !strings.Contains(out.Body.String(), `"Owner":1001`) || !strings.Contains(out.Body.String(), `"First":"first"`) {
		t.Fatal(out.Body.String())
	}
	for _, key := range []string{"UserId", "TenantId", "Signature", "Action", "AccessKeyId"} {
		send("call", `{"Action":"ListJobs","Params":{"`+key+`":"2"}}`, 400)
	}
	send("call", `{"Action":"ListAllJobs"}`, 403)
	send("call", `{"Action":"CreateBucket"}`, 404)
	auth.Scope = openapi.ScopeReadonly
	send("call", `{"Action":"AddPipeline"}`, 403)
	auth.Status = "Disabled"
	send("session", "{}", 401)
	auth.Status = "Active"
	send("session", "{}", 401)
	login(200)
	send("logout", "{}", 200)
	send("session", "{}", 401)
}

func TestEmbeddedConsole(t *testing.T) {
	for _, path := range []string{"", "app.js", "app.css"} {
		w := httptest.NewRecorder()
		(&gateway{api: openapi.NewServer("MPS", "test", nil)}).static(w, httptest.NewRequest("GET", "/console/"+path, nil))
		if w.Code != 200 || w.Body.Len() == 0 || w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("missing console asset %s", path)
		}
	}
}
