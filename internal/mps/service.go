package mps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/secret"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// EndpointPolicy is one entry of the platform's endpoint allowlist: the S3
// compatible endpoints tenants may register their own buckets on, together
// with how each endpoint is addressed (DESIGN-PLATFORM.md 5.2/5.3). An
// empty allowlist means no own bucket can be registered.
type EndpointPolicy struct {
	// Endpoint is a host or host:port. A scheme is accepted and ignored.
	Endpoint string `yaml:"endpoint"`
	// Region is used when the tenant does not pass one.
	Region string `yaml:"region"`
	// PathStyle selects path style addressing (bucket in the path) over
	// virtual host style.
	PathStyle bool `yaml:"path_style"`
	// UseSSL selects https.
	UseSSL bool `yaml:"use_ssl"`
}

func normalizeEndpoint(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	return strings.TrimSuffix(s, "/")
}

// Service implements the MPS business logic: bucket authorization, template
// resolution, job validation and submission.
type Service struct {
	store  *Store
	stores *storage.Registry
	box    *secret.Box
	logger *slog.Logger

	// EndpointAllowlist is the platform's list of endpoints tenants may
	// register their own buckets on.
	EndpointAllowlist []EndpointPolicy

	mu         sync.Mutex
	ownClients map[string]ownClient // storage clients of own buckets, by tenant and name
}

type ownClient struct {
	store storage.Store
}

func NewService(store *Store, stores *storage.Registry, box *secret.Box, logger *slog.Logger) *Service {
	return &Service{store: store, stores: stores, box: box, logger: logger, ownClients: map[string]ownClient{}}
}

// ---------------------------------------------------------------- buckets

// AuthorizeBucket resolves a bucket inside the caller's tenant. A name
// that is not registered for this tenant does not exist for it: there is no
// way to reach, or even detect, another tenant's bucket (G-30).
func (s *Service) AuthorizeBucket(ctx context.Context, tenantID int64, name string) (*Bucket, error) {
	if name == "" {
		return nil, openapi.MissingParameter("Bucket")
	}
	b, err := s.store.GetBucket(ctx, tenantID, name)
	if err != nil {
		return nil, err
	}
	if b.Status == BucketDisabled {
		return nil, openapi.NotFound("InvalidBucket.Disabled", "bucket %q is disabled", name)
	}
	return b, nil
}

// ResolveBucketStore authorizes a bucket and returns the store instance to
// read and write it with: a platform store for platform buckets, a client
// built from the tenant's credentials for own buckets.
func (s *Service) ResolveBucketStore(ctx context.Context, tenantID int64, name string) (*Bucket, storage.Store, error) {
	b, err := s.AuthorizeBucket(ctx, tenantID, name)
	if err != nil {
		return nil, nil, err
	}
	st, err := s.storeFor(b)
	if err != nil {
		return nil, nil, err
	}
	return b, st, nil
}

func (s *Service) storeFor(b *Bucket) (storage.Store, error) {
	if b.Kind != BucketKindOwn {
		return s.stores.Get(b.Store)
	}
	policy, ok := s.policyFor(b.Endpoint)
	if !ok {
		return nil, openapi.NewError("InvalidBucket.NotAccessible", 400,
			"endpoint %q of bucket %q is no longer in the platform allowlist", b.Endpoint, b.Name)
	}
	// The cache key carries everything the client is built from, so a
	// credential rotation or an addressing change on the platform side
	// takes effect without a restart.
	key := fmt.Sprintf("%d/%s/%d/%v/%v", b.TenantID, b.Name, b.UpdatedAt.UnixMilli(), policy.PathStyle, policy.UseSSL)

	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.ownClients[key]; ok {
		return c.store, nil
	}
	secretKey, err := s.box.Decrypt(b.SecretCipher)
	if err != nil {
		return nil, fmt.Errorf("decrypt credentials of bucket %q: %w", b.Name, err)
	}
	st, err := newOwnStore(key, policy, b.Region, b.AccessKeyID, secretKey)
	if err != nil {
		return nil, err
	}
	// Drop the clients this bucket had before (older credentials or
	// addressing) so rotations do not pile up.
	prefix := fmt.Sprintf("%d/%s/", b.TenantID, b.Name)
	for k := range s.ownClients {
		if strings.HasPrefix(k, prefix) {
			delete(s.ownClients, k)
		}
	}
	s.ownClients[key] = ownClient{store: st}
	return st, nil
}

// newOwnStore builds a client for a tenant's own storage. Addressing
// (path style or virtual host, http or https) is a property of the
// endpoint and comes from the platform's allowlist entry, never from the
// tenant.
func newOwnStore(name string, policy EndpointPolicy, region, accessKeyID, secretKey string) (storage.Store, error) {
	pathStyle := policy.PathStyle
	return storage.NewS3Store("own:"+name, storage.S3Config{
		Endpoint: policy.Endpoint, Region: region, AccessKey: accessKeyID, SecretKey: secretKey,
		UseSSL: policy.UseSSL, PathStyle: &pathStyle,
	})
}

// CreatePlatformBucket registers a bucket in a platform storage instance
// and makes sure it exists there. Only the platform administrator and
// service accounts may do this (the API layer enforces it).
func (s *Service) CreatePlatformBucket(ctx context.Context, tenantID int64, name, storeName string) (*Bucket, error) {
	if err := storage.ValidateBucket(name); err != nil {
		return nil, openapi.InvalidParameter("%s", err.Error())
	}
	if storeName == "" {
		storeName = s.stores.Default().Name()
	}
	st, err := s.stores.Get(storeName)
	if err != nil {
		return nil, openapi.InvalidParameter("%s", err.Error())
	}
	b := Bucket{Name: name, TenantID: tenantID, Kind: BucketKindPlatform, Store: storeName, Status: BucketActive}
	if err := s.store.CreateBucket(ctx, b); err != nil {
		return nil, err
	}
	if err := st.EnsureBucket(ctx, name); err != nil {
		// Keep the registry consistent with the storage.
		_ = s.store.DeleteBucket(ctx, tenantID, name)
		s.logger.Error("mps: failed to create bucket in store", "bucket", name, "store", storeName, "error", err)
		return nil, openapi.InternalError("failed to create bucket %q in store: %v", name, err)
	}
	return s.store.GetBucket(ctx, tenantID, name)
}

// RegisterBucketInput is a tenant owned bucket registration.
type RegisterBucketInput struct {
	Name            string
	Endpoint        string
	Region          string
	AccessKeyID     string
	AccessKeySecret string
}

func (s *Service) policyFor(endpoint string) (EndpointPolicy, bool) {
	want := normalizeEndpoint(endpoint)
	for _, p := range s.EndpointAllowlist {
		if normalizeEndpoint(p.Endpoint) == want {
			p.Endpoint = want
			return p, true
		}
	}
	return EndpointPolicy{}, false
}

func (s *Service) requireOwnBucketReady(endpoint string) (EndpointPolicy, error) {
	policy, ok := s.policyFor(endpoint)
	if !ok {
		return policy, openapi.InvalidParameter("endpoint %q is not in the platform allowlist", endpoint)
	}
	if !s.box.Encrypted() {
		return policy, openapi.Forbidden("registering own buckets requires a configured master key")
	}
	return policy, nil
}

// RegisterBucket registers a bucket in the tenant's own S3 compatible
// storage. The endpoint must be allowlisted, the secret is encrypted with
// the master key before it is stored, and the bucket is probed (exists,
// write, read, list, delete) so an incompatible storage fails here instead
// of in the middle of a job.
func (s *Service) RegisterBucket(ctx context.Context, tenantID int64, in RegisterBucketInput) (*Bucket, error) {
	if err := storage.ValidateBucket(in.Name); err != nil {
		return nil, openapi.InvalidParameter("%s", err.Error())
	}
	if in.Endpoint == "" {
		return nil, openapi.MissingParameter("Endpoint")
	}
	if in.AccessKeyID == "" {
		return nil, openapi.MissingParameter("AccessKeyId")
	}
	if in.AccessKeySecret == "" {
		return nil, openapi.MissingParameter("AccessKeySecret")
	}
	policy, err := s.requireOwnBucketReady(in.Endpoint)
	if err != nil {
		return nil, err
	}
	region := in.Region
	if region == "" {
		region = policy.Region
	}
	st, err := newOwnStore("probe", policy, region, in.AccessKeyID, in.AccessKeySecret)
	if err != nil {
		return nil, openapi.InvalidParameter("%s", err.Error())
	}
	if err := s.probe(ctx, st, in.Name); err != nil {
		return nil, err
	}
	cipher, err := s.box.Encrypt(in.AccessKeySecret)
	if err != nil {
		return nil, openapi.InternalError("failed to encrypt bucket credentials")
	}
	now := time.Now().UTC()
	b := Bucket{
		Name: in.Name, TenantID: tenantID, Kind: BucketKindOwn, Status: BucketActive,
		Endpoint: policy.Endpoint, Region: region, AccessKeyID: in.AccessKeyID, SecretCipher: cipher,
		LastValidatedAt: &now,
	}
	if err := s.store.CreateBucket(ctx, b); err != nil {
		return nil, err
	}
	s.logger.Info("mps: own bucket registered", "user_id", tenantID, "bucket", b.Name, "endpoint", b.Endpoint)
	return s.store.GetBucket(ctx, tenantID, in.Name)
}

// UpdateBucketCredentials replaces the credentials of an own bucket after a
// successful probe.
func (s *Service) UpdateBucketCredentials(ctx context.Context, tenantID int64, name, accessKeyID, accessKeySecret string) (*Bucket, error) {
	b, err := s.store.GetBucket(ctx, tenantID, name)
	if err != nil {
		return nil, err
	}
	if b.Kind != BucketKindOwn {
		return nil, openapi.InvalidParameter("bucket %q is not a tenant owned bucket", name)
	}
	if accessKeyID == "" {
		return nil, openapi.MissingParameter("AccessKeyId")
	}
	if accessKeySecret == "" {
		return nil, openapi.MissingParameter("AccessKeySecret")
	}
	policy, err := s.requireOwnBucketReady(b.Endpoint)
	if err != nil {
		return nil, err
	}
	st, err := newOwnStore("probe", policy, b.Region, accessKeyID, accessKeySecret)
	if err != nil {
		return nil, openapi.InvalidParameter("%s", err.Error())
	}
	if err := s.probe(ctx, st, name); err != nil {
		return nil, err
	}
	cipher, err := s.box.Encrypt(accessKeySecret)
	if err != nil {
		return nil, openapi.InternalError("failed to encrypt bucket credentials")
	}
	if err := s.store.UpdateBucketCredentials(ctx, tenantID, name, accessKeyID, cipher, db.Now()); err != nil {
		return nil, err
	}
	return s.store.GetBucket(ctx, tenantID, name)
}

// ValidateBucket runs the compatibility probe again with the stored
// credentials and records the result.
func (s *Service) ValidateBucket(ctx context.Context, tenantID int64, name string) (*Bucket, error) {
	b, err := s.store.GetBucket(ctx, tenantID, name)
	if err != nil {
		return nil, err
	}
	st, err := s.storeFor(b)
	if err != nil {
		return nil, openapi.InternalError("failed to open bucket %q: %v", name, err)
	}
	if err := s.probe(ctx, st, name); err != nil {
		return nil, err
	}
	if err := s.store.MarkBucketValidated(ctx, tenantID, name, db.Now()); err != nil {
		return nil, err
	}
	return s.store.GetBucket(ctx, tenantID, name)
}

// SetBucketStatus disables or enables a bucket. A disabled bucket cannot be
// referenced by new or running jobs. Only tenant owned buckets can be
// switched by the tenant itself; platform buckets need a trusted caller.
func (s *Service) SetBucketStatus(ctx context.Context, tenantID int64, name, status string, trusted bool) (*Bucket, error) {
	if status != BucketActive && status != BucketDisabled {
		return nil, openapi.InvalidParameter("Status must be Active or Disabled")
	}
	b, err := s.store.GetBucket(ctx, tenantID, name)
	if err != nil {
		return nil, err
	}
	if b.Kind == BucketKindPlatform && !trusted {
		return nil, openapi.Forbidden("platform bucket %q can only be disabled by the platform administrator or a service account", name)
	}
	if err := s.store.SetBucketStatus(ctx, tenantID, name, status); err != nil {
		return nil, err
	}
	return s.store.GetBucket(ctx, tenantID, name)
}

func (s *Service) ListBuckets(ctx context.Context, tenantID int64) ([]Bucket, error) {
	return s.store.ListBuckets(ctx, tenantID)
}

// DeleteBucket removes a registration. Objects in the bucket are not
// touched.
func (s *Service) DeleteBucket(ctx context.Context, tenantID int64, name string) error {
	return s.store.DeleteBucket(ctx, tenantID, name)
}

// probe runs the compatibility probe of DESIGN-PLATFORM.md 5.2: the bucket
// must exist, and one write, read, list and delete must succeed. Only the
// failing step and the storage's own error text are reported; credentials
// never appear in the platform's logs.
func (s *Service) probe(ctx context.Context, st storage.Store, bucket string) error {
	fail := func(step string, err error) error {
		s.logger.Warn("mps: bucket probe failed", "bucket", bucket, "step", step)
		return openapi.NewError("InvalidBucket.NotAccessible", 400, "bucket %q is not usable: %s: %v", bucket, step, err)
	}
	exists, err := st.BucketExists(ctx, bucket)
	if err != nil {
		return fail("check", err)
	}
	if !exists {
		return fail("check", fmt.Errorf("the bucket does not exist on the endpoint"))
	}
	key := ".openvaas-probe/" + idgen.Alnum(16)
	payload := []byte("openvaas bucket probe " + key)
	if _, err := st.Put(ctx, bucket, key, bytes.NewReader(payload), int64(len(payload)), storage.PutOptions{}); err != nil {
		return fail("write", err)
	}
	rc, _, err := st.Get(ctx, bucket, key, storage.GetOptions{})
	if err != nil {
		return fail("read", err)
	}
	got, readErr := io.ReadAll(rc)
	rc.Close()
	if readErr != nil {
		return fail("read", readErr)
	}
	if !bytes.Equal(got, payload) {
		return fail("read", fmt.Errorf("the object read back differs from the object written"))
	}
	objs, err := st.List(ctx, bucket, ".openvaas-probe/", 10)
	if err != nil {
		return fail("list", err)
	}
	found := false
	for _, o := range objs {
		if o.Key == key {
			found = true
		}
	}
	if !found {
		return fail("list", fmt.Errorf("the object just written was not listed"))
	}
	if err := st.Delete(ctx, bucket, key); err != nil {
		return fail("delete", err)
	}
	return nil
}

// ---------------------------------------------------------------- templates

// TemplateInput is a template create / update request.
type TemplateInput struct {
	Name   string `json:"Name"`
	Config string `json:"-"`
}

// CreateTemplate validates and stores a template, returning the stored row.
func (s *Service) CreateTemplate(ctx context.Context, kind string, tenantID int64, name, config string, validate func(string) error) (*Template, error) {
	if strings.TrimSpace(name) == "" {
		return nil, openapi.MissingParameter("Name")
	}
	if err := validate(config); err != nil {
		return nil, openapi.InvalidParameter("%s", err.Error())
	}
	return s.store.CreateTemplate(ctx, kind, tenantID, name, config)
}

func (s *Service) UpdateTemplate(ctx context.Context, kind string, id, tenantID int64, name, config string, validate func(string) error) (*Template, error) {
	if config != "" {
		if err := validate(config); err != nil {
			return nil, openapi.InvalidParameter("%s", err.Error())
		}
	}
	if err := s.store.UpdateTemplate(ctx, kind, id, tenantID, name, config); err != nil {
		return nil, err
	}
	t, err := s.store.GetTemplate(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	if t.TenantID != tenantID {
		return nil, openapi.NotFound(templateNotFoundCode(kind), "%s template %d does not exist", kind, id)
	}
	return t, nil
}

func (s *Service) DeleteTemplate(ctx context.Context, kind string, id, tenantID int64) error {
	return s.store.DeleteTemplate(ctx, kind, id, tenantID)
}

func (s *Service) ListTemplates(ctx context.Context, kind string, tenantID int64, pageNo, pageSize int) ([]Template, int64, error) {
	return s.store.ListTemplates(ctx, kind, tenantID, pageNo, pageSize)
}

// GetOwnedTemplate loads a template and enforces tenant ownership.
func (s *Service) GetOwnedTemplate(ctx context.Context, kind string, id, tenantID int64) (*Template, error) {
	t, err := s.store.GetTemplate(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	if t.TenantID != tenantID {
		return nil, openapi.NotFound(templateNotFoundCode(kind), "%s template %d does not exist", kind, id)
	}
	return t, nil
}

// QueryTemplates returns the templates of the tenant among the given ids.
func (s *Service) QueryTemplates(ctx context.Context, kind string, tenantID int64, ids []int64) ([]Template, error) {
	all, err := s.store.GetTemplatesByIDs(ctx, kind, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Template, 0, len(all))
	for _, t := range all {
		if t.TenantID == tenantID {
			out = append(out, t)
		}
	}
	return out, nil
}

// ValidateTranscodeConfig checks a transcode template JSON document.
func ValidateTranscodeConfig(raw string) error {
	_, err := ffmpeg.ParseTranscodeTemplate(raw)
	return err
}

// ValidateSnapshotConfig checks a snapshot template JSON document.
func ValidateSnapshotConfig(raw string) error {
	var t ffmpeg.SnapshotTemplate
	if err := json.Unmarshal([]byte(raw), &t); err != nil {
		return fmt.Errorf("invalid snapshot template JSON: %w", err)
	}
	return t.Normalize().Validate()
}

// ValidateWatermarkConfig checks a watermark template JSON document.
func ValidateWatermarkConfig(raw string) error {
	var w ffmpeg.Watermark
	if err := json.Unmarshal([]byte(raw), &w); err != nil {
		return fmt.Errorf("invalid watermark template JSON: %w", err)
	}
	if w.TemplateID.Int64() != 0 {
		return fmt.Errorf("TemplateId is not allowed inside a watermark template")
	}
	if w.Type == "" || w.Content == "" {
		return fmt.Errorf("Type and Content are required")
	}
	if !strings.EqualFold(w.Type, "Text") && !strings.EqualFold(w.Type, "Image") {
		return fmt.Errorf("Type must be Text or Image")
	}
	if w.Opacity < 0 || w.Opacity > 1 {
		return fmt.Errorf("Opacity must be between 0 and 1")
	}
	return nil
}

// ResolveTranscodeTemplate returns the effective template of an output:
// the referenced or inline template plus per-output watermarks and
// encryption settings.
func (s *Service) ResolveTranscodeTemplate(ctx context.Context, tenantID int64, o Output) (ffmpeg.TranscodeTemplate, error) {
	var tpl ffmpeg.TranscodeTemplate
	var err error
	switch {
	case o.TemplateID.Int64() != 0:
		t, err := s.GetOwnedTemplate(ctx, KindTranscode, o.TemplateID.Int64(), tenantID)
		if err != nil {
			return tpl, err
		}
		tpl, err = ffmpeg.ParseTranscodeTemplate(t.Config)
		if err != nil {
			return tpl, openapi.InternalError("stored template %d is invalid: %v", t.ID, err)
		}
	case o.Template != "":
		tpl, err = ffmpeg.ParseTranscodeTemplate(o.Template)
		if err != nil {
			return tpl, openapi.InvalidParameter("Outputs.Template: %v", err)
		}
	default:
		return tpl, openapi.MissingParameter("Outputs.TemplateId")
	}
	for i, w := range tpl.Watermarks {
		if w.TemplateID.Int64() == 0 {
			continue
		}
		resolved, err := s.resolveWatermark(ctx, tenantID, w)
		if err != nil {
			return tpl, err
		}
		tpl.Watermarks[i] = resolved
	}
	for _, w := range o.Watermarks {
		resolved, err := s.resolveWatermark(ctx, tenantID, w)
		if err != nil {
			return tpl, err
		}
		tpl.Watermarks = append(tpl.Watermarks, resolved)
	}
	if o.Encryption != nil {
		if tpl.TransConfig == nil {
			tpl.TransConfig = &ffmpeg.TransConfig{}
		}
		tpl.TransConfig.Encryption = o.Encryption
	}
	if err := tpl.Validate(); err != nil {
		return tpl, openapi.InvalidParameter("%v", err)
	}
	return tpl, nil
}

// resolveWatermark merges a watermark template reference with inline
// overrides.
func (s *Service) resolveWatermark(ctx context.Context, tenantID int64, w ffmpeg.Watermark) (ffmpeg.Watermark, error) {
	if w.TemplateID.Int64() == 0 {
		return w, nil
	}
	t, err := s.GetOwnedTemplate(ctx, KindWatermark, w.TemplateID.Int64(), tenantID)
	if err != nil {
		return w, err
	}
	var base ffmpeg.Watermark
	if err := json.Unmarshal([]byte(t.Config), &base); err != nil {
		return w, openapi.InternalError("stored watermark template %d is invalid: %v", t.ID, err)
	}
	base.TemplateID = w.TemplateID
	mergeWatermark(&base, w)
	return base, nil
}

func mergeWatermark(base *ffmpeg.Watermark, over ffmpeg.Watermark) {
	if over.Type != "" {
		base.Type = over.Type
	}
	if over.Content != "" {
		base.Content = over.Content
	}
	if over.Position != "" {
		base.Position = over.Position
	}
	if over.OffsetX != 0 {
		base.OffsetX = over.OffsetX
	}
	if over.OffsetY != 0 {
		base.OffsetY = over.OffsetY
	}
	if over.Opacity != 0 {
		base.Opacity = over.Opacity
	}
	if over.Width != 0 {
		base.Width = over.Width
	}
	if over.Height != 0 {
		base.Height = over.Height
	}
	if over.FontSize != 0 {
		base.FontSize = over.FontSize
	}
	if over.FontColor != "" {
		base.FontColor = over.FontColor
	}
	if over.FontFile != "" {
		base.FontFile = over.FontFile
	}
	if over.StartTime != 0 {
		base.StartTime = over.StartTime
	}
	if over.Duration != 0 {
		base.Duration = over.Duration
	}
}

// ResolveSnapshotTemplate merges a snapshot template with job overrides.
func (s *Service) ResolveSnapshotTemplate(ctx context.Context, tenantID int64, cfg *SnapshotConfig) (ffmpeg.SnapshotTemplate, error) {
	var tpl ffmpeg.SnapshotTemplate
	if cfg == nil {
		return tpl, openapi.MissingParameter("SnapshotConfig")
	}
	switch {
	case cfg.TemplateID.Int64() != 0:
		t, err := s.GetOwnedTemplate(ctx, KindSnapshot, cfg.TemplateID.Int64(), tenantID)
		if err != nil {
			return tpl, err
		}
		if err := json.Unmarshal([]byte(t.Config), &tpl); err != nil {
			return tpl, openapi.InternalError("stored snapshot template %d is invalid: %v", t.ID, err)
		}
	case cfg.Template != "":
		if err := json.Unmarshal([]byte(cfg.Template), &tpl); err != nil {
			return tpl, openapi.InvalidParameter("SnapshotConfig.Template: %v", err)
		}
	}
	if cfg.Type != "" {
		tpl.Type = cfg.Type
	}
	if cfg.Count != 0 {
		tpl.Count = cfg.Count
	}
	if cfg.Interval != 0 {
		tpl.Interval = cfg.Interval
	}
	if cfg.Time != 0 {
		tpl.Times = []float64{cfg.Time}
	}
	if cfg.StartTime != 0 {
		tpl.StartTime = cfg.StartTime
	}
	if cfg.EndTime != 0 {
		tpl.EndTime = cfg.EndTime
	}
	if cfg.Width != 0 {
		tpl.Width = cfg.Width
	}
	if cfg.Height != 0 {
		tpl.Height = cfg.Height
	}
	if cfg.Format != "" {
		tpl.Format = cfg.Format
	}
	if cfg.Rows != 0 {
		tpl.Rows = cfg.Rows
	}
	if cfg.Cols != 0 {
		tpl.Cols = cfg.Cols
	}
	tpl = tpl.Normalize()
	if err := tpl.Validate(); err != nil {
		return tpl, openapi.InvalidParameter("%v", err)
	}
	return tpl, nil
}

// ---------------------------------------------------------------- pipelines

// PipelineInput is a pipeline create / update request.
type PipelineInput struct {
	ID           int64
	Name         string
	State        string
	NotifyConfig NotifyConfig
	// CapabilityClass selects the worker class that runs the pipeline's
	// jobs. Empty keeps the default class (create) or the current one
	// (update).
	CapabilityClass string
	// MaxConcurrency limits how many jobs of the pipeline are in flight
	// (running or waiting in a queue); 0 means no limit. nil keeps the
	// current value on update.
	MaxConcurrency *int
}

func validateQuota(q int) error {
	if q < 0 || q > 10000 {
		return openapi.InvalidParameter("MaxConcurrency must be between 0 and 10000")
	}
	return nil
}

func (s *Service) CreatePipeline(ctx context.Context, tenantID int64, in PipelineInput) (*Pipeline, error) {
	if strings.TrimSpace(in.Name) == "" {
		return nil, openapi.MissingParameter("Name")
	}
	if in.State == "" {
		in.State = PipelineActive
	}
	if in.State != PipelineActive && in.State != PipelinePaused {
		return nil, openapi.InvalidParameter("State must be Active or Paused")
	}
	if err := validateNotify(in.NotifyConfig); err != nil {
		return nil, err
	}
	class := in.CapabilityClass
	if class == "" {
		class = DefaultCapabilityClass
	}
	if !ValidCapabilityClass(class) {
		return nil, openapi.InvalidParameter("CapabilityClass must be 1-64 characters of lowercase letters, digits, '.', '_' and '-'")
	}
	p := &Pipeline{ID: in.ID, TenantID: tenantID, Name: in.Name, State: in.State, NotifyConfig: in.NotifyConfig, CapabilityClass: class}
	if in.MaxConcurrency != nil {
		if err := validateQuota(*in.MaxConcurrency); err != nil {
			return nil, err
		}
		p.MaxConcurrency = *in.MaxConcurrency
	}
	p.NotifyConfig.Secret, _ = s.box.Encrypt(p.NotifyConfig.Secret)
	if err := s.store.CreatePipeline(ctx, p); err != nil {
		return nil, err
	}
	return s.store.GetPipeline(ctx, p.ID)
}

func (s *Service) UpdatePipeline(ctx context.Context, tenantID int64, in PipelineInput) (*Pipeline, error) {
	if in.ID == 0 {
		return nil, openapi.MissingParameter("PipelineId")
	}
	if in.State != "" && in.State != PipelineActive && in.State != PipelinePaused {
		return nil, openapi.InvalidParameter("State must be Active or Paused")
	}
	existing, err := s.GetOwnedPipeline(ctx, in.ID, tenantID)
	if err != nil {
		return nil, err
	}
	if in.CapabilityClass != "" && !ValidCapabilityClass(in.CapabilityClass) {
		return nil, openapi.InvalidParameter("CapabilityClass must be 1-64 characters of lowercase letters, digits, '.', '_' and '-'")
	}
	p := &Pipeline{ID: in.ID, TenantID: tenantID, Name: in.Name, State: in.State, CapabilityClass: in.CapabilityClass, MaxConcurrency: existing.MaxConcurrency}
	if in.MaxConcurrency != nil {
		if err := validateQuota(*in.MaxConcurrency); err != nil {
			return nil, err
		}
		p.MaxConcurrency = *in.MaxConcurrency
	}
	if in.NotifyConfig.Type != "" {
		if err := validateNotify(in.NotifyConfig); err != nil {
			return nil, err
		}
		p.NotifyConfig = in.NotifyConfig
		p.NotifyConfig.Secret, _ = s.box.Encrypt(p.NotifyConfig.Secret)
	} else {
		p.NotifyConfig = existing.NotifyConfig
	}
	if err := s.store.UpdatePipeline(ctx, p); err != nil {
		return nil, err
	}
	return s.store.GetPipeline(ctx, in.ID)
}

func validateNotify(n NotifyConfig) error {
	switch n.Type {
	case "", "None":
		return nil
	case "Webhook":
		if n.URL == "" {
			return openapi.MissingParameter("NotifyConfig.URL")
		}
		if !strings.HasPrefix(n.URL, "http://") && !strings.HasPrefix(n.URL, "https://") {
			return openapi.InvalidParameter("NotifyConfig.URL must be an http(s) URL")
		}
		return nil
	default:
		return openapi.InvalidParameter("NotifyConfig.Type must be Webhook or None")
	}
}

func (s *Service) DeletePipeline(ctx context.Context, id, tenantID int64) error {
	return s.store.DeletePipeline(ctx, id, tenantID)
}

func (s *Service) GetOwnedPipeline(ctx context.Context, id, tenantID int64) (*Pipeline, error) {
	p, err := s.store.GetPipeline(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.TenantID != tenantID {
		return nil, openapi.NotFound("InvalidPipelineId.NotFound", "pipeline %d does not exist", id)
	}
	return p, nil
}

func (s *Service) ListPipelines(ctx context.Context, tenantID int64, pageNo, pageSize int, name string) ([]Pipeline, int64, error) {
	return s.store.ListPipelines(ctx, tenantID, pageNo, pageSize, name)
}

// resolvePipeline returns the pipeline a job is submitted to, creating the
// tenant's default pipeline on first use.
func (s *Service) resolvePipeline(ctx context.Context, tenantID, pipelineID int64) (int64, error) {
	if pipelineID != 0 {
		p, err := s.GetOwnedPipeline(ctx, pipelineID, tenantID)
		if err != nil {
			return 0, err
		}
		return p.ID, nil
	}
	p, err := s.store.GetPipelineByName(ctx, tenantID, "default")
	if err == nil {
		return p.ID, nil
	}
	var apiErr *openapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "InvalidPipeline.NotFound" {
		return 0, err
	}
	created := &Pipeline{TenantID: tenantID, Name: "default", State: PipelineActive}
	if err := s.store.CreatePipeline(ctx, created); err != nil {
		// Another request may have created it concurrently.
		if p, e2 := s.store.GetPipelineByName(ctx, tenantID, "default"); e2 == nil {
			return p.ID, nil
		}
		return 0, err
	}
	return created.ID, nil
}

// ---------------------------------------------------------------- jobs

// SubmitJobsInput is a transcode job submission.
type SubmitJobsInput struct {
	Input           Input
	Outputs         []Output
	OutputBucket    string
	OutputLocation  string
	PipelineID      int64
	UserData        string
	ClientRequestID string
	Priority        int
}

// SubmitJobs validates and enqueues a transcode job.
func (s *Service) SubmitJobs(ctx context.Context, tenantID int64, in SubmitJobsInput) ([]*Job, error) {
	if in.Input.Bucket == "" {
		return nil, openapi.MissingParameter("Input.Bucket")
	}
	if in.Input.Object == "" {
		return nil, openapi.MissingParameter("Input.Object")
	}
	if err := storage.ValidateKey(in.Input.Object); err != nil {
		return nil, openapi.InvalidParameter("Input.Object %q is not a valid object key", in.Input.Object)
	}
	inBucket, err := s.AuthorizeBucket(ctx, tenantID, in.Input.Bucket)
	if err != nil {
		return nil, err
	}
	outBucketName := in.OutputBucket
	if outBucketName == "" {
		outBucketName = in.Input.Bucket
	}
	if _, err := s.AuthorizeBucket(ctx, tenantID, outBucketName); err != nil {
		return nil, err
	}
	if len(in.Outputs) == 0 {
		return nil, openapi.MissingParameter("Outputs")
	}
	if len(in.Outputs) > 20 {
		return nil, openapi.InvalidParameter("a job accepts at most 20 outputs")
	}
	if in.Priority < 0 || in.Priority > 9 {
		return nil, openapi.InvalidParameter("Priority must be between 0 and 9")
	}

	// Validate every output and assign variant names inside HLS groups.
	variants := map[string]map[string]bool{}
	for i := range in.Outputs {
		o := &in.Outputs[i]
		if o.OutputObject == "" {
			return nil, openapi.MissingParameter(fmt.Sprintf("Outputs.%d.OutputObject", i+1))
		}
		if err := storage.ValidateKey(o.OutputObject); err != nil {
			return nil, openapi.InvalidParameter("Outputs.%d.OutputObject %q is not a valid object key", i+1, o.OutputObject)
		}
		tpl, err := s.ResolveTranscodeTemplate(ctx, tenantID, *o)
		if err != nil {
			return nil, err
		}
		want := tpl.OutputExtension()
		if got := strings.ToLower(path.Ext(o.OutputObject)); got != want {
			return nil, openapi.InvalidParameter("Outputs.%d.OutputObject %q must end with %q for container %s",
				i+1, o.OutputObject, want, ffmpeg.NormalizeFormat(tpl.Container.Format))
		}
		if want == ".m3u8" {
			if variants[o.OutputObject] == nil {
				variants[o.OutputObject] = map[string]bool{}
			}
			if o.Variant == "" {
				if o.TemplateID.Int64() != 0 {
					o.Variant = fmt.Sprintf("t%d", o.TemplateID.Int64())
				} else {
					o.Variant = fmt.Sprintf("v%d", i+1)
				}
			}
			if !validVariantName(o.Variant) {
				return nil, openapi.InvalidParameter("Outputs.%d.Variant %q may only contain letters, digits, '-' and '_'", i+1, o.Variant)
			}
			if variants[o.OutputObject][o.Variant] {
				return nil, openapi.InvalidParameter("Outputs.%d.Variant %q is duplicated for %q", i+1, o.Variant, o.OutputObject)
			}
			variants[o.OutputObject][o.Variant] = true
		}
	}

	pipelineID, err := s.resolvePipeline(ctx, tenantID, in.PipelineID)
	if err != nil {
		return nil, err
	}
	if err := s.checkInputExists(ctx, inBucket, in.Input.Object); err != nil {
		return nil, err
	}

	job := &Job{
		ID: idgen.Hex(16), TenantID: tenantID, Type: JobTypeTranscode, State: StateSubmitted,
		PipelineID: pipelineID, Input: in.Input, Outputs: in.Outputs, OutputBucket: outBucketName,
		OutputLocation: strings.Trim(in.OutputLocation, "/"), UserData: in.UserData,
		ClientRequestID: in.ClientRequestID, Priority: in.Priority,
	}
	created, existing, err := s.store.CreateJob(ctx, job)
	if err != nil {
		return nil, err
	}
	if !created {
		return []*Job{existing}, nil
	}
	return []*Job{job}, nil
}

func validVariantName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// checkInputExists fails fast when the source object is missing. Storage
// outages are logged but do not block submission; the worker reports them.
func (s *Service) checkInputExists(ctx context.Context, b *Bucket, key string) error {
	// The store the bucket lives in: a platform instance, or the tenant's
	// own storage for an own bucket.
	st, err := s.storeFor(b)
	if err != nil {
		return openapi.AsError(err)
	}
	if _, err := st.Head(ctx, b.Name, key); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return openapi.NotFound("InvalidInput.NotFound", "input object %s/%s does not exist", b.Name, key)
		}
		s.logger.Warn("mps: input existence check failed", "bucket", b.Name, "object", key, "error", err)
	}
	return nil
}

// SubmitSnapshotJob enqueues a snapshot / sprite job.
func (s *Service) SubmitSnapshotJob(ctx context.Context, tenantID int64, in struct {
	Input           Input
	SnapshotConfig  SnapshotConfig
	OutputBucket    string
	OutputLocation  string
	PipelineID      int64
	UserData        string
	ClientRequestID string
	Priority        int
}) (*Job, error) {
	if in.Input.Bucket == "" {
		return nil, openapi.MissingParameter("Input.Bucket")
	}
	if in.Input.Object == "" {
		return nil, openapi.MissingParameter("Input.Object")
	}
	if err := storage.ValidateKey(in.Input.Object); err != nil {
		return nil, openapi.InvalidParameter("Input.Object %q is not a valid object key", in.Input.Object)
	}
	if in.SnapshotConfig.OutputObject == "" {
		return nil, openapi.MissingParameter("SnapshotConfig.OutputObject")
	}
	if err := storage.ValidateKey(in.SnapshotConfig.OutputObject); err != nil {
		return nil, openapi.InvalidParameter("SnapshotConfig.OutputObject %q is not a valid object key", in.SnapshotConfig.OutputObject)
	}
	inBucket, err := s.AuthorizeBucket(ctx, tenantID, in.Input.Bucket)
	if err != nil {
		return nil, err
	}
	outBucketName := in.OutputBucket
	if outBucketName == "" {
		outBucketName = in.Input.Bucket
	}
	if _, err := s.AuthorizeBucket(ctx, tenantID, outBucketName); err != nil {
		return nil, err
	}
	if _, err := s.ResolveSnapshotTemplate(ctx, tenantID, &in.SnapshotConfig); err != nil {
		return nil, err
	}
	pipelineID, err := s.resolvePipeline(ctx, tenantID, in.PipelineID)
	if err != nil {
		return nil, err
	}
	if err := s.checkInputExists(ctx, inBucket, in.Input.Object); err != nil {
		return nil, err
	}
	cfg := in.SnapshotConfig
	job := &Job{
		ID: idgen.Hex(16), TenantID: tenantID, Type: JobTypeSnapshot, State: StateSubmitted,
		PipelineID: pipelineID, Input: in.Input, SnapshotConfig: &cfg, OutputBucket: outBucketName,
		OutputLocation: strings.Trim(in.OutputLocation, "/"), UserData: in.UserData,
		ClientRequestID: in.ClientRequestID, Priority: in.Priority,
	}
	created, existing, err := s.store.CreateJob(ctx, job)
	if err != nil {
		return nil, err
	}
	if !created {
		return existing, nil
	}
	return job, nil
}

// SubmitSimpleJob enqueues a MediaInfo or Analysis job.
func (s *Service) SubmitSimpleJob(ctx context.Context, tenantID int64, jobType string, in struct {
	Input           Input
	AnalysisConfig  *ffmpeg.AnalysisConfig
	PipelineID      int64
	UserData        string
	ClientRequestID string
	Priority        int
}) (*Job, error) {
	if in.Input.Bucket == "" {
		return nil, openapi.MissingParameter("Input.Bucket")
	}
	if in.Input.Object == "" {
		return nil, openapi.MissingParameter("Input.Object")
	}
	if err := storage.ValidateKey(in.Input.Object); err != nil {
		return nil, openapi.InvalidParameter("Input.Object %q is not a valid object key", in.Input.Object)
	}
	b, err := s.AuthorizeBucket(ctx, tenantID, in.Input.Bucket)
	if err != nil {
		return nil, err
	}
	pipelineID, err := s.resolvePipeline(ctx, tenantID, in.PipelineID)
	if err != nil {
		return nil, err
	}
	if err := s.checkInputExists(ctx, b, in.Input.Object); err != nil {
		return nil, err
	}
	job := &Job{
		ID: idgen.Hex(16), TenantID: tenantID, Type: jobType, State: StateSubmitted,
		PipelineID: pipelineID, Input: in.Input, AnalysisConfig: in.AnalysisConfig, UserData: in.UserData,
		ClientRequestID: in.ClientRequestID, Priority: in.Priority,
	}
	created, existing, err := s.store.CreateJob(ctx, job)
	if err != nil {
		return nil, err
	}
	if !created {
		return existing, nil
	}
	return job, nil
}

// QueryJobs returns the tenant's jobs among the given ids.
func (s *Service) QueryJobs(ctx context.Context, tenantID int64, ids []string) ([]*Job, error) {
	if len(ids) == 0 {
		return nil, openapi.MissingParameter("JobIds")
	}
	if len(ids) > 100 {
		return nil, openapi.InvalidParameter("at most 100 job ids per request")
	}
	jobs, err := s.store.ListJobsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*Job, 0, len(jobs))
	for _, j := range jobs {
		if j.TenantID == tenantID {
			out = append(out, j)
		}
	}
	return out, nil
}

func (s *Service) GetOwnedJob(ctx context.Context, id string, tenantID int64) (*Job, error) {
	j, err := s.store.GetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	if j.TenantID != tenantID {
		return nil, openapi.NotFound("InvalidJobId.NotFound", "job %q does not exist", id)
	}
	return j, nil
}

func (s *Service) CancelJob(ctx context.Context, id string, tenantID int64) (*Job, error) {
	j, err := s.store.RequestCancel(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if Terminal(j.State) && j.State != StateCanceled {
		return nil, openapi.Conflict("InvalidJob.State", "job %q is already %s and cannot be canceled", id, j.State)
	}
	return j, nil
}

// ---------------------------------------------------------------- workflows

// CreateWorkflow validates and stores a workflow.
func (s *Service) CreateWorkflow(ctx context.Context, tenantID int64, name string, topo Topology) (*Workflow, error) {
	if strings.TrimSpace(name) == "" {
		return nil, openapi.MissingParameter("Name")
	}
	if err := ValidateTopology(topo); err != nil {
		return nil, openapi.InvalidParameter("%v", err)
	}
	w := &Workflow{TenantID: tenantID, Name: name, Topology: topo, State: WorkflowInactive}
	if err := s.store.CreateWorkflow(ctx, w); err != nil {
		return nil, err
	}
	return s.store.GetWorkflow(ctx, w.ID)
}

func (s *Service) UpdateWorkflow(ctx context.Context, tenantID, id int64, name string, topo *Topology) (*Workflow, error) {
	if id == 0 {
		return nil, openapi.MissingParameter("MediaWorkflowId")
	}
	if _, err := s.GetOwnedWorkflow(ctx, id, tenantID); err != nil {
		return nil, err
	}
	w := &Workflow{ID: id, TenantID: tenantID, Name: name}
	if topo != nil {
		if err := ValidateTopology(*topo); err != nil {
			return nil, openapi.InvalidParameter("%v", err)
		}
		w.Topology = *topo
	}
	if err := s.store.UpdateWorkflow(ctx, w, topo != nil); err != nil {
		return nil, err
	}
	return s.store.GetWorkflow(ctx, id)
}

func (s *Service) DeleteWorkflow(ctx context.Context, tenantID, id int64) error {
	return s.store.DeleteWorkflow(ctx, id, tenantID)
}

func (s *Service) GetOwnedWorkflow(ctx context.Context, id, tenantID int64) (*Workflow, error) {
	w, err := s.store.GetWorkflow(ctx, id)
	if err != nil {
		return nil, err
	}
	if w.TenantID != tenantID {
		return nil, openapi.NotFound("InvalidMediaWorkflowId.NotFound", "workflow %d does not exist", id)
	}
	return w, nil
}

func (s *Service) ListWorkflows(ctx context.Context, tenantID int64, pageNo, pageSize int, name string) ([]Workflow, int64, error) {
	return s.store.ListWorkflows(ctx, tenantID, pageNo, pageSize, name)
}

func (s *Service) SetWorkflowState(ctx context.Context, tenantID, id int64, state string) (*Workflow, error) {
	w, err := s.GetOwnedWorkflow(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	w.State = state
	if err := s.store.UpdateWorkflow(ctx, w, false); err != nil {
		return nil, err
	}
	return s.store.GetWorkflow(ctx, id)
}

// ValidateTopology checks a workflow graph: known activity types, valid
// dependencies and no cycles.
func ValidateTopology(t Topology) error {
	if len(t.Activities) == 0 {
		return fmt.Errorf("Topology.Activities must not be empty")
	}
	for id, a := range t.Activities {
		switch a.Type {
		case JobTypeTranscode, JobTypeSnapshot, JobTypeMediaInfo, JobTypeAnalysis:
		default:
			return fmt.Errorf("activity %q has unsupported Type %q", id, a.Type)
		}
		if a.Type == JobTypeTranscode {
			if _, ok := a.Parameters["Outputs"]; !ok {
				return fmt.Errorf("activity %q of type Transcode requires Parameters.Outputs", id)
			}
		}
	}
	for node, deps := range t.Dependencies {
		if _, ok := t.Activities[node]; !ok {
			return fmt.Errorf("Dependencies references unknown activity %q", node)
		}
		for _, d := range deps {
			if _, ok := t.Activities[d]; !ok {
				return fmt.Errorf("Dependencies of %q references unknown activity %q", node, d)
			}
			if d == node {
				return fmt.Errorf("activity %q cannot depend on itself", node)
			}
		}
	}
	// Cycle detection (Kahn).
	indeg := map[string]int{}
	rev := map[string][]string{}
	for node, deps := range t.Dependencies {
		indeg[node] = len(deps)
		for _, d := range deps {
			rev[d] = append(rev[d], node)
		}
	}
	var queue []string
	for id := range t.Activities {
		if indeg[id] == 0 {
			queue = append(queue, id)
		}
	}
	visited := 0
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		visited++
		for _, m := range rev[n] {
			indeg[m]--
			if indeg[m] == 0 {
				queue = append(queue, m)
			}
		}
	}
	if visited != len(t.Activities) {
		return fmt.Errorf("Topology contains a dependency cycle")
	}
	return nil
}
