package openapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/idgen"
)

// Role is the identity role behind an access key.
type Role string

const (
	RoleUser    Role = "user"    // regular tenant
	RoleService Role = "service" // trusted service account (may act for a tenant)
	RoleRoot    Role = "root"    // platform administrator
)

// Principal is the authenticated identity of a request.
type Principal struct {
	TenantID    int64
	AccessKeyID string
	Role        Role
	Name        string
	Status      string
	// Scope is "full" (default) or "readonly". A readonly key may only
	// call query actions.
	Scope string
}

// Scopes of an access key.
const (
	ScopeFull     = "full"
	ScopeReadonly = "readonly"
)

// ScopeOfAction reports the scope an action needs: query actions
// generally need read access. Sensitive key export requires full access.
func ScopeOfAction(name string) string {
	if name == "DescribeVodPlayerAccessKey" {
		return "write"
	}
	for _, prefix := range []string{"Query", "List", "Search", "Get", "Describe"} {
		if strings.HasPrefix(name, prefix) {
			return "read"
		}
	}
	return "write"
}

// Authenticator resolves an access key id to a principal and its secret.
type Authenticator interface {
	LookupAccessKey(ctx context.Context, accessKeyID string) (Principal, string, error)
}

// AuthLevel is the identity level an action requires.
type AuthLevel int

const (
	AuthNone    AuthLevel = iota // no signature required
	AuthUser                     // any valid access key
	AuthService                  // service account or root
	AuthRoot                     // root only
)

func (l AuthLevel) String() string {
	switch l {
	case AuthNone:
		return "none"
	case AuthUser:
		return "user"
	case AuthService:
		return "service"
	case AuthRoot:
		return "root"
	}
	return "unknown"
}

func (l AuthLevel) allows(role Role) bool {
	switch l {
	case AuthNone:
		return true
	case AuthUser:
		return role == RoleUser || role == RoleService || role == RoleRoot
	case AuthService:
		return role == RoleService || role == RoleRoot
	case AuthRoot:
		return role == RoleRoot
	}
	return false
}

// Handler processes one action. Returning a non-nil error produces the
// standard error envelope; *Error values control code and HTTP status.
type Handler func(ctx context.Context, req *Request) (any, error)

// Action is a registered API action.
type Action struct {
	Name    string
	Version string
	Auth    AuthLevel
	Doc     string
	Handler Handler
	// Request and Response are the contract types of an action registered
	// with RegisterTyped (nil for untyped actions). The contract generator
	// reflects over them.
	Request   reflect.Type
	Response  reflect.Type
	userScope UserScope
}

// Request is a parsed OpenAPI request.
type Request struct {
	Action     string
	Version    string
	Params     url.Values
	Principal  Principal
	RequestID  string
	RemoteAddr string
	HTTP       *http.Request
	tenantID   int64
}

// TenantID returns the effective user ID resolved by the server.
func (r *Request) TenantID() int64 {
	return r.tenantID
}

// IsCommonParam reports whether a parameter is part of the RPC envelope.
func IsCommonParam(name string) bool {
	switch name {
	case "Action", "Version", "Format", "AccessKeyId", "Signature", "SignatureMethod",
		"SignatureVersion", "SignatureNonce", "Timestamp", "SecurityToken", "TenantId":
		return true
	}
	return false
}

// AuditRecord describes one API call for the operation log.
type AuditRecord struct {
	Time        time.Time
	RequestID   string
	Action      string
	Version     string
	TenantID    int64 // the tenant the call acted on
	AccessKeyID string
	Role        Role
	ClientIP    string
	Status      int
	Code        string // the error code of a failed call
	Duration    time.Duration
	Params      url.Values
}

// Server routes RPC actions, authenticates requests and formats responses.
type Server struct {
	Service      string
	Version      string
	Auth         Authenticator
	Nonces       NonceStore
	MaxSkew      time.Duration
	MaxBodyBytes int64
	Logger       *slog.Logger
	Now          func() time.Time
	// OnAction is called after every action with its outcome (metrics hook).
	OnAction func(action string, status int, dur time.Duration)
	// Authorize optionally applies service-specific action permissions after authentication.
	Authorize func(ctx context.Context, principal Principal, action string) error
	// RateLimit, when set, is consulted after authentication and before
	// the action runs. It reports whether the call is allowed and, when
	// it is not, how long the caller should wait (sent as Retry-After).
	RateLimit func(ctx context.Context, req *Request) (retryAfter time.Duration, allowed bool)
	// Audit, when set, receives a record of every call that named an
	// action, successful or not.
	Audit func(rec AuditRecord)

	mu      sync.RWMutex
	actions map[string]Action
}

// NewServer creates a server for a service name and API version.
func NewServer(service, version string, auth Authenticator) *Server {
	return &Server{
		Service:      service,
		Version:      version,
		Auth:         auth,
		Nonces:       NewMemoryNonceStore(),
		MaxSkew:      15 * time.Minute,
		MaxBodyBytes: 8 << 20,
		Logger:       slog.Default(),
		Now:          time.Now,
		actions:      map[string]Action{},
	}
}

// Register adds an action.
func (s *Server) Register(name string, level AuthLevel, doc string, h Handler) {
	s.RegisterVersioned(name, s.Version, level, doc, h)
}

// RegisterVersioned adds an action that accepts a specific API version.
func (s *Server) RegisterVersioned(name, version string, level AuthLevel, doc string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.actions[name]; dup {
		panic("openapi: duplicate action " + name)
	}
	s.actions[name] = Action{Name: name, Version: version, Auth: level, Doc: doc, Handler: h}
}

// SetUserScope configures how a registered action selects its user.
func (s *Server) SetUserScope(name string, scope UserScope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.actions[name]
	if !ok {
		panic("openapi: unknown action " + name)
	}
	a.userScope = scope
	s.actions[name] = a
}

// Actions returns registered actions sorted by name.
func (s *Server) Actions() []Action {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Action, 0, len(s.actions))
	for _, a := range s.actions {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Server) lookup(name string) (Action, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.actions[name]
	return a, ok
}

type ctxKey int

const requestIDKey ctxKey = iota

// RequestIDFromContext returns the request id attached by the server.
func RequestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey).(string); ok {
		return v
	}
	return ""
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.serveAction(w, r, "")
}

func (s *Server) serveAction(w http.ResponseWriter, r *http.Request, expected string) {
	start := s.now()
	requestID := idgen.RequestID()
	// Even a signed GET can return upload tickets or temporary media URLs.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Acs-Request-Id", requestID)
	w.Header().Set("X-Request-Id", requestID)

	var principal Principal
	var auditUserID int64
	fail := func(action string, params url.Values, err error) {
		s.fail(w, r, requestID, start, action, principal, auditUserID, params, AsError(err))
	}

	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		fail("", nil, &Error{Code: "MethodNotAllowed", Message: "Only GET and POST are supported", HTTPStatus: http.StatusMethodNotAllowed})
		return
	}
	if s.MaxBodyBytes > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, s.MaxBodyBytes)
	}
	if err := r.ParseForm(); err != nil {
		fail("", nil, InvalidParameter("failed to parse request parameters: %v", err))
		return
	}
	params := url.Values(r.Form)
	action := r.Form.Get("Action")
	if action == "" {
		fail("", params, MissingParameter("Action"))
		return
	}
	// The RPC signature binds Action. A path alias can never change it.
	if expected != "" && (expected != action || len(params["Action"]) != 1) {
		fail("", params, InvalidParameter("Action must match the request path"))
		return
	}
	a, ok := s.lookup(action)
	if !ok {
		fail(action, params, ErrInvalidAction(action))
		return
	}
	if v := r.Form.Get("Version"); v != "" && v != a.Version && v != s.Version {
		fail(action, params, ErrInvalidVersion(v))
		return
	}

	if a.Auth != AuthNone {
		var err error
		principal, err = s.authenticate(r, params)
		if err != nil {
			fail(action, params, err)
			return
		}
		auditUserID = principal.TenantID
		if !a.Auth.allows(principal.Role) {
			fail(action, params, Forbidden("Action %s requires %s identity", action, a.Auth))
			return
		}
		if principal.Status != "" && principal.Status != "Active" {
			fail(action, params, ErrTenantDisabled())
			return
		}
		if principal.Scope == ScopeReadonly && ScopeOfAction(action) == "write" {
			fail(action, params, Forbidden("Action %s requires an access key with full scope", action))
			return
		}
		if s.Authorize != nil {
			if err := s.Authorize(r.Context(), principal, action); err != nil {
				fail(action, params, err)
				return
			}
		}
	}

	req := &Request{
		Action:     action,
		Version:    a.Version,
		Params:     params,
		Principal:  principal,
		RequestID:  requestID,
		RemoteAddr: r.RemoteAddr,
		HTTP:       r,
	}
	ctx := context.WithValue(r.Context(), requestIDKey, requestID)

	tenantID, err := s.resolveUserScope(ctx, req, a.userScope)
	if err != nil {
		fail(action, params, err)
		return
	}
	req.tenantID = tenantID
	if tenantID > 0 {
		auditUserID = tenantID
	}
	if s.RateLimit != nil && a.Auth != AuthNone {
		if retryAfter, allowed := s.RateLimit(ctx, req); !allowed {
			fail(action, params, ThrottlingAfter(retryAfter))
			return
		}
	}

	result, err := s.invoke(ctx, a, req)
	if err != nil {
		fail(action, params, err)
		return
	}
	status := http.StatusOK
	WriteJSON(w, status, requestID, result)
	s.log(r, requestID, action, status, start, principal, "")
	s.after(r, requestID, a.Version, action, principal, auditUserID, status, "", start, params)
}

func (s *Server) invoke(ctx context.Context, a Action, req *Request) (result any, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			s.Logger.Error("openapi: action panicked", "action", a.Name, "panic", rec)
			err = InternalError("action %s panicked", a.Name)
		}
	}()
	return a.Handler(ctx, req)
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) authenticate(r *http.Request, params map[string][]string) (Principal, error) {
	form := r.Form
	ak := form.Get("AccessKeyId")
	if ak == "" {
		return Principal{}, ErrIncompleteSignature("AccessKeyId is missing")
	}
	sig := form.Get("Signature")
	if sig == "" {
		return Principal{}, ErrIncompleteSignature("Signature is missing")
	}
	if m := form.Get("SignatureMethod"); m != "" && m != "HMAC-SHA1" {
		return Principal{}, InvalidParameter("SignatureMethod %q is not supported", m)
	}
	if v := form.Get("SignatureVersion"); v != "" && v != "1.0" {
		return Principal{}, InvalidParameter("SignatureVersion %q is not supported", v)
	}
	ts := form.Get("Timestamp")
	if ts == "" {
		return Principal{}, ErrIncompleteSignature("Timestamp is missing")
	}
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return Principal{}, InvalidParameter("Timestamp %q is not a valid RFC3339 timestamp", ts)
	}
	if d := s.now().Sub(t); d > s.MaxSkew || d < -s.MaxSkew {
		return Principal{}, ErrTimestampExpired()
	}
	nonce := form.Get("SignatureNonce")
	if nonce == "" {
		return Principal{}, ErrIncompleteSignature("SignatureNonce is missing")
	}
	if s.Auth == nil {
		return Principal{}, InternalError("no authenticator configured")
	}
	principal, secret, err := s.Auth.LookupAccessKey(r.Context(), ak)
	if err != nil {
		return Principal{}, AsError(err)
	}
	if principal.Status == "Disabled" {
		return Principal{}, ErrAccessKeyDisabled()
	}
	if !VerifySignature(r.Method, params, secret, sig) {
		return Principal{}, ErrSignatureDoesNotMatch()
	}
	if s.Nonces != nil {
		used, err := s.Nonces.CheckAndSet(r.Context(), ak+":"+nonce, 2*s.MaxSkew)
		if err != nil {
			return Principal{}, ServiceUnavailable("nonce store is unavailable")
		}
		if used {
			return Principal{}, ErrSignatureNonceUsed()
		}
	}
	return principal, nil
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, requestID string, start time.Time, action string, p Principal, tenantID int64, params url.Values, e *Error) {
	status := e.HTTPStatus
	if status == 0 {
		status = http.StatusInternalServerError
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	WriteJSON(w, status, requestID, e)
	s.log(r, requestID, action, status, start, p, e.Code)
	s.after(r, requestID, "", action, p, tenantID, status, e.Code, start, params)
}

// after runs the metrics and audit hooks of a finished call.
func (s *Server) after(r *http.Request, requestID, version, action string, p Principal, tenantID int64, status int, code string, start time.Time, params url.Values) {
	dur := s.now().Sub(start)
	if s.OnAction != nil {
		s.OnAction(action, status, dur)
	}
	if s.Audit != nil && action != "" {
		s.Audit(AuditRecord{
			Time: s.now(), RequestID: requestID, Action: action, Version: version,
			TenantID: tenantID, AccessKeyID: p.AccessKeyID, Role: p.Role, ClientIP: ClientIP(r),
			Status: status, Code: code, Duration: dur, Params: params,
		})
	}
}

func (s *Server) log(r *http.Request, requestID, action string, status int, start time.Time, p Principal, errCode string) {
	if s.Logger == nil {
		return
	}
	attrs := []any{
		"request_id", requestID,
		"action", action,
		"status", status,
		"duration_ms", s.now().Sub(start).Milliseconds(),
		"client_ip", ClientIP(r),
	}
	if p.TenantID != 0 {
		attrs = append(attrs, "tenant_id", p.TenantID, "ak", p.AccessKeyID)
	}
	if errCode != "" {
		attrs = append(attrs, "code", errCode)
		s.Logger.Warn("openapi request failed", attrs...)
		return
	}
	s.Logger.Info("openapi request", attrs...)
}

// WriteJSON writes the standard response envelope with RequestId.
func WriteJSON(w http.ResponseWriter, status int, requestID string, body any) {
	out := map[string]json.RawMessage{}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			status = http.StatusInternalServerError
			raw = []byte(`{"Code":"InternalError","Message":"failed to encode response"}`)
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) == nil {
			out = m
		} else {
			// Non-object results are wrapped.
			raw2, _ := json.Marshal(map[string]json.RawMessage{"Result": raw})
			_ = json.Unmarshal(raw2, &out)
		}
	}
	out["RequestId"] = json.RawMessage(strconv.Quote(requestID))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}

// ClientIP extracts the client address, honoring X-Forwarded-For when present.
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	if xr := r.Header.Get("X-Real-IP"); xr != "" {
		return xr
	}
	addr := r.RemoteAddr
	if i := strings.LastIndexByte(addr, ':'); i > 0 && !strings.Contains(addr[i:], "]") {
		return addr[:i]
	}
	return addr
}
