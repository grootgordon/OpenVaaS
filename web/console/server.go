// Package console embeds the shared MPS and VOD console and its same-origin session adapter.
package console

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/ratelimit"
)

//go:embed static/*
var assets embed.FS

const lifetime = 8 * time.Hour

type session struct {
	key     string
	digest  [32]byte
	owner   int64
	role    openapi.Role
	expires time.Time
}

type gateway struct {
	api      *openapi.Server
	logins   *ratelimit.Memory
	actions  map[string]openapi.Action
	mu       sync.Mutex
	sessions map[string]session
}

func Mount(mux *http.ServeMux, api *openapi.Server) {
	g := &gateway{api: api, logins: ratelimit.NewMemory(), actions: make(map[string]openapi.Action), sessions: make(map[string]session)}
	for _, a := range api.Actions() {
		if a.Auth == openapi.AuthUser || a.Auth == openapi.AuthRoot {
			g.actions[a.Name] = a
		}
	}
	mux.Handle("POST /console/api/{op}", http.NewCrossOriginProtection().Handler(http.HandlerFunc(g.serve)))
	mux.HandleFunc("GET /console/", g.static)
}

func (g *gateway) static(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/console/")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: http: https:; frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
	switch name {
	case "", "index.html":
		name = "index.html"
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case "openvaas.svg":
		w.Header().Set("Content-Type", "image/svg+xml")
	case "app.js", "hls.min.js":
		name += ".gz"
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case "app.css":
		name += ".gz"
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	default:
		http.NotFound(w, r)
		return
	}
	b, err := assets.ReadFile("static/" + name)
	if err != nil {
		http.Error(w, "Console assets unavailable", 503)
		return
	}
	if name == "index.html" && g.api.Service == "VOD" {
		b = bytes.ReplaceAll(b, []byte(`data-service="MPS"`), []byte(`data-service="VOD"`))
		b = bytes.ReplaceAll(b, []byte("媒体处理控制台"), []byte("视频点播控制台"))
	}
	if strings.HasSuffix(name, ".gz") {
		w.Header().Set("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
		} else {
			reader, err := gzip.NewReader(bytes.NewReader(b))
			if err != nil {
				http.Error(w, "Invalid console asset", 500)
				return
			}
			defer reader.Close()
			_, _ = io.Copy(w, reader)
			return
		}
	}
	_, _ = w.Write(b)
}

func (g *gateway) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, reason, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"Reason": reason, "Message": message})
	}
	if r.Header.Get("X-OpenVaaS-Console") != "1" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		fail(403, "origin", "请从控制台页面发起请求")
		return
	}
	var in struct {
		AccessKeyId     string
		AccessKeySecret string
		Action          string
		Params          map[string]any
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	decoder.UseNumber()
	if decoder.Decode(&in) != nil {
		fail(400, "malformed", "请求格式错误")
		return
	}
	cookieName := "openvaas_" + strings.ToLower(g.api.Service)
	token := ""
	if c, err := r.Cookie(cookieName); err == nil {
		token = c.Value
	}
	setCookie := func(value string, maxAge int) {
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: value, MaxAge: maxAge, Path: "/console/api/", HttpOnly: true, Secure: r.TLS != nil || strings.HasPrefix(r.Header.Get("Origin"), "https://"), SameSite: http.SameSiteStrictMode})
	}
	op := r.PathValue("op")
	g.mu.Lock()
	s, found := g.sessions[token]
	if op == "logout" || (found && time.Now().After(s.expires)) {
		delete(g.sessions, token)
		found = false
	}
	g.mu.Unlock()
	if op == "logout" {
		setCookie("", -1)
		_, _ = io.WriteString(w, "{}")
		return
	}
	if op == "login" {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if backoff, ok, _ := g.logins.Allow(r.Context(), host, ratelimit.Limit{QPS: 1, Burst: 10}); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(backoff.Seconds())))
			fail(429, "rateLimited", "登录请求过多，请稍后重试")
			return
		}
		if in.AccessKeyId == "" || in.AccessKeySecret == "" {
			fail(400, "missingKey", "请填写访问密钥")
			return
		}
		s = session{key: in.AccessKeyId, digest: sha256.Sum256([]byte(in.AccessKeySecret)), expires: time.Now().Add(lifetime)}
	} else if !found {
		fail(401, "signIn", "请重新登录")
		return
	}

	// Bind the session to the original key, and recheck revocation and scope on every request.
	p, secret, err := g.api.Auth.LookupAccessKey(r.Context(), s.key)
	digest := sha256.Sum256([]byte(secret))
	if err != nil || subtle.ConstantTimeCompare(s.digest[:], digest[:]) != 1 || p.Status != "Active" ||
		(p.Role != openapi.RoleUser && p.Role != openapi.RoleRoot) ||
		(op != "login" && (p.TenantID != s.owner || p.Role != s.role)) {
		if op != "login" {
			g.mu.Lock()
			delete(g.sessions, token)
			g.mu.Unlock()
			setCookie("", -1)
		}
		fail(401, "invalidKey", "访问密钥无效、已停用或无控制台权限")
		return
	}
	if op == "login" {
		s.owner, s.role = p.TenantID, p.Role
		fresh := idgen.Token(32)
		g.mu.Lock()
		delete(g.sessions, token)
		for k, old := range g.sessions {
			if time.Now().After(old.expires) {
				delete(g.sessions, k)
			}
		}
		if len(g.sessions) >= 10000 {
			g.mu.Unlock()
			fail(503, "sessionsFull", "会话已满，请稍后重试")
			return
		}
		g.sessions[fresh] = s
		g.mu.Unlock()
		setCookie(fresh, int(lifetime.Seconds()))
	}
	if op == "login" || op == "session" {
		if p.Scope == "" {
			p.Scope = openapi.ScopeFull
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Name": p.Name, "Role": p.Role, "Scope": p.Scope, "AccessKeyId": p.AccessKeyID, "UserId": p.TenantID, "Expires": s.expires, "Audit": g.actions["DescribeOperationLogs"].Name != ""})
		return
	}
	a, ok := g.actions[in.Action]
	if op != "call" || !ok {
		fail(404, "unavailable", "操作未启用")
		return
	}
	for name, v := range in.Params {
		prefix, _, _ := strings.Cut(name, ".")
		if openapi.IsCommonParam(prefix) || strings.EqualFold(prefix, "TenantId") || (strings.EqualFold(prefix, "UserId") && p.Role != openapi.RoleRoot) {
			fail(400, "businessOnly", "请仅填写业务参数")
			return
		}
		if ids, ok := v.([]any); ok && strings.HasSuffix(name, "Ids") {
			for i, id := range ids {
				in.Params[name+"."+strconv.Itoa(i+1)] = id
			}
			delete(in.Params, name)
			continue
		}
		// Keep the exact representation of nested JSON and large integer IDs.
		if _, ok := v.(string); !ok {
			raw, _ := json.Marshal(v)
			in.Params[name] = string(raw)
		}
	}
	// Sign locally and go through the ordinary gateway, including rate limits,
	// action authorization, readonly checks and the operation log.
	values, err := openapi.NewClient("", s.key, secret, a.Version).BuildParams(a.Name, in.Params)
	if err != nil {
		fail(400, "invalidParams", "请求参数无效")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "/", strings.NewReader(values.Encode()))
	if err != nil {
		fail(500, "buildFailed", "请求构建失败")
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = r.RemoteAddr
	g.api.ServeHTTP(w, req)
}
