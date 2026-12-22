package vod

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log/slog"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/httpx"
	"github.com/grootgordon/OpenVaaS/pkg/identity"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// Service implements the VOD business logic.
type Service struct {
	cfg     Config
	store   *Store
	ident   *identity.Store
	stores  *storage.Registry
	mps     *MPSClient
	logger  *slog.Logger
	metrics *httpx.Metrics
	// provisioned caches the tenants whose one-time provisioning (bucket,
	// MPS pipeline, default domain, default template group) has completed.
	provisioned sync.Map
}

func NewService(cfg Config, store *Store, ident *identity.Store, stores *storage.Registry, mps *MPSClient, logger *slog.Logger, metrics *httpx.Metrics) *Service {
	return &Service{cfg: cfg, store: store, ident: ident, stores: stores, mps: mps, logger: logger, metrics: metrics}
}

func isNotFoundCode(err error, code string) bool {
	var e *openapi.Error
	return errors.As(err, &e) && e.Code == code
}

func extOf(name string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
}

var videoExts = map[string]bool{
	"mp4": true, "mov": true, "m4v": true, "mkv": true, "flv": true, "avi": true, "wmv": true, "ts": true,
	"mpeg": true, "mpg": true, "webm": true, "rmvb": true, "rm": true, "3gp": true, "asf": true, "mts": true,
	"vob": true, "ogv": true, "f4v": true, "m3u8": true,
}

var imageExts = map[string]bool{"jpg": true, "jpeg": true, "png": true, "gif": true, "bmp": true, "webp": true}

var attachedExts = map[string]bool{
	"srt": true, "vtt": true, "ass": true, "ssa": true, "lrc": true, "ttml": true, "dfxp": true,
	"txt": true, "json": true, "xml": true, "pdf": true, "zip": true,
}

func parseTags(s string) []string {
	var out []string
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	if out == nil {
		out = []string{}
	}
	return out
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------- tenants

// Settings returns the VOD settings of a tenant, provisioning the tenant
// (bucket, MPS pipeline, default domain and template group) on first use.
// Every step is idempotent, so a partially provisioned tenant (for example
// after an MPS outage) is completed on the next call.
func (s *Service) Settings(ctx context.Context, tenantID int64) (*TenantSettings, error) {
	if _, done := s.provisioned.Load(tenantID); done {
		return s.store.GetSettings(ctx, tenantID)
	}
	st, err := s.settingsRow(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	store, err := s.stores.Get(st.Store)
	if err != nil {
		return nil, openapi.InternalError("%s", err.Error())
	}
	if err := store.EnsureBucket(ctx, st.Bucket); err != nil {
		return nil, openapi.InternalError("failed to create bucket %q: %v", st.Bucket, err)
	}
	if st.MPSPipelineID == 0 {
		mpsClient := s.mps.ForUser(tenantID)
		if err := mpsClient.CreateBucket(ctx, st.Bucket, ""); err != nil && !openapi.IsCode(err, "EntityAlreadyExists.Bucket") {
			return nil, err
		}
		events := []string{"TranscodeComplete", "SnapshotComplete", "MediaInfoComplete", "AnalysisComplete"}
		pipelineID, err := mpsClient.EnsurePipeline(ctx, "openvod", s.cfg.MPS.CallbackURL, s.cfg.MPS.CallbackSecret, events)
		if err != nil {
			return nil, err
		}
		if err := s.store.SetMPSPipeline(ctx, tenantID, pipelineID); err != nil {
			return nil, err
		}
		st.MPSPipelineID = pipelineID
	}
	if err := s.ensureDefaultDomain(ctx, tenantID); err != nil {
		return nil, err
	}
	if err := s.ensureDefaultTemplateGroup(ctx, tenantID); err != nil {
		return nil, err
	}
	s.provisioned.Store(tenantID, struct{}{})
	return st, nil
}

// settingsRow returns the tenant's settings row, creating it (bucket name,
// play key, quotas) when the tenant has none yet. It performs no remote
// calls, so it is safe to use from the provisioning steps themselves.
func (s *Service) settingsRow(ctx context.Context, tenantID int64) (*TenantSettings, error) {
	st, err := s.store.GetSettings(ctx, tenantID)
	if err == nil {
		return st, nil
	}
	if !isNotFoundCode(err, "EntityNotExists.User") {
		return nil, err
	}
	if _, err := s.ident.GetTenant(ctx, tenantID); err != nil {
		return nil, err
	}
	st = &TenantSettings{
		TenantID: tenantID, Store: s.stores.Default().Name(), PlayKey: idgen.Alnum(32),
		QuotaStorageBytes: s.cfg.Quota.StorageBytes, QuotaTranscodeSeconds: s.cfg.Quota.TranscodeSeconds,
	}
	if s.cfg.Storage.PerTenantBucket {
		st.Bucket = s.cfg.Storage.BucketPrefix + strconv.FormatInt(tenantID, 10)
	} else {
		st.Bucket = s.cfg.Storage.SharedBucket
	}
	if err := s.store.UpsertSettings(ctx, st); err != nil {
		return nil, err
	}
	return st, nil
}

func (s *Service) objectStore(st *TenantSettings) (storage.Store, error) {
	store, err := s.stores.Get(st.Store)
	if err != nil {
		return nil, openapi.InternalError("%s", err.Error())
	}
	return store, nil
}

func (s *Service) checkStorageQuota(ctx context.Context, st *TenantSettings, add int64) error {
	if st.QuotaStorageBytes <= 0 || add <= 0 {
		return nil
	}
	used, err := s.store.StorageBytes(ctx, st.TenantID)
	if err != nil {
		return err
	}
	if used+add > st.QuotaStorageBytes {
		return openapi.NewError("QuotaExceeded.Storage", 403, "storage quota exceeded: %d of %d bytes are used", used, st.QuotaStorageBytes)
	}
	return nil
}

func (s *Service) checkTranscodeQuota(ctx context.Context, st *TenantSettings, seconds float64) error {
	if st.QuotaTranscodeSeconds <= 0 || seconds <= 0 {
		return nil
	}
	used, err := s.store.MonthTranscodeSeconds(ctx, st.TenantID)
	if err != nil {
		return err
	}
	if used+seconds > float64(st.QuotaTranscodeSeconds) {
		return openapi.NewError("QuotaExceeded.Transcode", 403, "monthly transcode quota exceeded: %.0f of %d seconds are used", used, st.QuotaTranscodeSeconds)
	}
	return nil
}

// ---------------------------------------------------------------- categories

const maxCategoryLevel = 3

func (s *Service) AddCategory(ctx context.Context, tenantID, parentID int64, name string, sort int) (*Category, error) {
	if strings.TrimSpace(name) == "" {
		return nil, openapi.MissingParameter("CategoryName")
	}
	level := 1
	if parentID != 0 {
		p, err := s.store.GetCategory(ctx, tenantID, parentID)
		if err != nil {
			return nil, err
		}
		level = p.Level + 1
		if level > maxCategoryLevel {
			return nil, openapi.InvalidParameter("categories cannot be nested more than %d levels deep", maxCategoryLevel)
		}
	}
	c := &Category{TenantID: tenantID, ParentID: parentID, Name: name, Level: level, Sort: sort}
	if err := s.store.CreateCategory(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Service) UpdateCategory(ctx context.Context, tenantID, id int64, name string, sort *int) (*Category, error) {
	c, err := s.store.GetCategory(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if name != "" {
		c.Name = name
	}
	if sort != nil {
		c.Sort = *sort
	}
	if err := s.store.UpdateCategory(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Service) DeleteCategory(ctx context.Context, tenantID, id int64) error {
	if _, err := s.store.GetCategory(ctx, tenantID, id); err != nil {
		return err
	}
	if n, err := s.store.CountCategoryChildren(ctx, tenantID, id); err != nil {
		return err
	} else if n > 0 {
		return openapi.Conflict("InvalidCategory.NotEmpty", "category %d has %d sub-categories", id, n)
	}
	if n, err := s.store.CountCategoryVideos(ctx, tenantID, id); err != nil {
		return err
	} else if n > 0 {
		return openapi.Conflict("InvalidCategory.NotEmpty", "category %d still contains %d videos", id, n)
	}
	return s.store.DeleteCategory(ctx, tenantID, id)
}

// GetCategories returns the root categories (with their sub-categories) or,
// when id is given, the sub-categories of that category.
func (s *Service) GetCategories(ctx context.Context, tenantID, id int64) ([]Category, error) {
	if id != 0 {
		if _, err := s.store.GetCategory(ctx, tenantID, id); err != nil {
			return nil, err
		}
		return s.store.ListCategories(ctx, tenantID, id)
	}
	all, err := s.store.ListAllCategories(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var build func(parent int64, level int) []Category
	build = func(parent int64, level int) []Category {
		var out []Category
		for _, c := range all {
			if c.ParentID == parent && c.Level == level {
				c.Children = build(c.ID, level+1)
				out = append(out, c)
			}
		}
		return out
	}
	roots := build(0, 1)
	if roots == nil {
		roots = []Category{}
	}
	return roots, nil
}

func (s *Service) categoryName(ctx context.Context, tenantID, id int64) string {
	if id == 0 {
		return ""
	}
	c, err := s.store.GetCategory(ctx, tenantID, id)
	if err != nil {
		return ""
	}
	return c.Name
}

// ---------------------------------------------------------------- upload

// UploadTicket is what CreateUpload* returns to the client.
type UploadTicket struct {
	ID            string
	UploadAddress string
	UploadAuth    string
}

// CreateUploadInput are the parameters of CreateUploadVideo.
type CreateUploadInput struct {
	Title           string
	FileName        string
	FileSize        int64
	Description     string
	Tags            string
	CoverURL        string
	CategoryID      int64
	TemplateGroupID int64
	WorkflowID      int64
	UserData        string
}

func (s *Service) newSession(ctx context.Context, st *TenantSettings, kind, id, objectKey string, expectedSize int64) (*UploadTicket, error) {
	token := idgen.Token(32)
	sess := &UploadSession{
		ID: id, Kind: kind, TenantID: st.TenantID, TokenHash: hashToken(token), Bucket: st.Bucket, ObjectKey: objectKey,
		ExpectedSize: expectedSize, Status: "Pending", ExpiresAt: time.Now().Add(s.cfg.Upload.TokenTTL),
	}
	if err := s.store.CreateUploadSession(ctx, sess); err != nil {
		return nil, err
	}
	addr, _ := json.Marshal(map[string]string{
		"Endpoint": strings.TrimRight(s.cfg.Server.PublicEndpoint, "/") + "/upload",
		"Bucket":   st.Bucket,
		"Object":   objectKey,
		"Id":       id,
		"Kind":     kind,
	})
	auth, _ := json.Marshal(map[string]string{
		"Id":          id,
		"Kind":        kind,
		"UploadToken": token,
		"Expiration":  sess.ExpiresAt.UTC().Format(time.RFC3339),
	})
	return &UploadTicket{
		ID:            id,
		UploadAddress: base64.StdEncoding.EncodeToString(addr),
		UploadAuth:    base64.StdEncoding.EncodeToString(auth),
	}, nil
}

// CreateUploadVideo registers a video and issues an upload credential.
func (s *Service) CreateUploadVideo(ctx context.Context, tenantID int64, in CreateUploadInput) (*UploadTicket, error) {
	ext := extOf(in.FileName)
	if !videoExts[ext] {
		return nil, openapi.InvalidParameter("FileName %q has an unsupported extension", in.FileName)
	}
	if in.FileSize > s.cfg.Upload.MaxSize {
		return nil, openapi.InvalidParameter("FileSize exceeds the maximum upload size of %d bytes", s.cfg.Upload.MaxSize)
	}
	if in.CategoryID != 0 {
		if _, err := s.store.GetCategory(ctx, tenantID, in.CategoryID); err != nil {
			return nil, err
		}
	}
	if in.TemplateGroupID != 0 {
		if _, err := s.store.GetTemplateGroup(ctx, tenantID, in.TemplateGroupID); err != nil {
			return nil, err
		}
	}
	st, err := s.Settings(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if err := s.checkStorageQuota(ctx, st, in.FileSize); err != nil {
		return nil, err
	}
	title := in.Title
	if title == "" {
		title = strings.TrimSuffix(path.Base(in.FileName), path.Ext(in.FileName))
	}
	id := idgen.Hex(16)
	v := &Video{
		VideoID: id, TenantID: tenantID, Title: title, Description: in.Description, CategoryID: in.CategoryID,
		Tags: parseTags(in.Tags), Status: StatusUploading, Bucket: st.Bucket,
		SourceKey: fmt.Sprintf("video/%s/source.%s", id, ext), TemplateGroupID: in.TemplateGroupID,
		WorkflowID: in.WorkflowID, UserData: in.UserData,
	}
	if err := s.store.CreateVideo(ctx, v); err != nil {
		return nil, err
	}
	return s.newSession(ctx, st, KindVideo, id, v.SourceKey, in.FileSize)
}

// CreateUploadImage registers an image and issues an upload credential.
func (s *Service) CreateUploadImage(ctx context.Context, tenantID int64, title, fileName, description, tags string, categoryID int64) (*UploadTicket, error) {
	ext := extOf(fileName)
	if !imageExts[ext] {
		return nil, openapi.InvalidParameter("ImageExt %q is not supported", ext)
	}
	if categoryID != 0 {
		if _, err := s.store.GetCategory(ctx, tenantID, categoryID); err != nil {
			return nil, err
		}
	}
	st, err := s.Settings(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if title == "" {
		title = strings.TrimSuffix(path.Base(fileName), path.Ext(fileName))
	}
	id := idgen.Hex(16)
	im := &Image{
		ImageID: id, TenantID: tenantID, Title: title, Description: description, CategoryID: categoryID,
		Tags: parseTags(tags), Bucket: st.Bucket, ObjectKey: fmt.Sprintf("image/%s.%s", id, ext), Format: ext,
	}
	if err := s.store.CreateImage(ctx, im); err != nil {
		return nil, err
	}
	return s.newSession(ctx, st, KindImage, id, im.ObjectKey, 0)
}

// CreateUploadAttachedFile registers an attached file and issues an upload credential.
func (s *Service) CreateUploadAttachedFile(ctx context.Context, tenantID int64, title, fileName, videoID string) (*UploadTicket, error) {
	ext := extOf(fileName)
	if !attachedExts[ext] {
		return nil, openapi.InvalidParameter("FileExt %q is not supported", ext)
	}
	if videoID != "" {
		if _, err := s.store.GetVideo(ctx, tenantID, videoID); err != nil {
			return nil, err
		}
	}
	st, err := s.Settings(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	id := idgen.Hex(16)
	f := &AttachedFile{
		FileID: id, TenantID: tenantID, VideoID: videoID, Title: title, FileName: fileName, FileExt: ext,
		Bucket: st.Bucket, ObjectKey: fmt.Sprintf("attached/%s.%s", id, ext), Status: StatusUploading,
	}
	if err := s.store.CreateAttachedFile(ctx, f); err != nil {
		return nil, err
	}
	return s.newSession(ctx, st, KindAttached, id, f.ObjectKey, 0)
}

// AuthorizeUpload validates an upload token and returns the session.
func (s *Service) AuthorizeUpload(ctx context.Context, kind, id, token string) (*UploadSession, error) {
	if token == "" {
		return nil, openapi.Forbidden("upload token is missing")
	}
	sess, err := s.store.GetUploadSession(ctx, id)
	if err != nil {
		return nil, err
	}
	if sess.Kind != kind {
		return nil, openapi.Forbidden("upload %q is not of kind %q", id, kind)
	}
	if sess.Status == "Completed" {
		return nil, openapi.Conflict("InvalidUpload.Status", "upload %q is already completed", id)
	}
	if time.Now().After(sess.ExpiresAt) {
		return nil, openapi.Forbidden("upload token has expired")
	}
	if hashToken(token) != sess.TokenHash {
		return nil, openapi.Forbidden("upload token is invalid")
	}
	return sess, nil
}

// RefreshUpload issues a new upload credential for a pending upload.
func (s *Service) RefreshUpload(ctx context.Context, tenantID int64, kind, id string) (*UploadTicket, error) {
	sess, err := s.store.GetUploadSession(ctx, id)
	if err != nil {
		return nil, err
	}
	if sess.TenantID != tenantID || sess.Kind != kind {
		return nil, notFound("InvalidUploadId.NotFound", "upload %q does not exist", id)
	}
	if sess.Status == "Completed" {
		return nil, openapi.Conflict("InvalidUpload.Status", "upload %q is already completed", id)
	}
	st, err := s.Settings(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return s.newSession(ctx, st, sess.Kind, sess.ID, sess.ObjectKey, sess.ExpectedSize)
}

// CompleteUpload finalizes an upload once the object is in the store.
func (s *Service) CompleteUpload(ctx context.Context, sess *UploadSession) error {
	st, err := s.Settings(ctx, sess.TenantID)
	if err != nil {
		return err
	}
	store, err := s.objectStore(st)
	if err != nil {
		return err
	}
	info, err := store.Head(ctx, sess.Bucket, sess.ObjectKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return openapi.NotFound("InvalidUpload.ObjectNotFound", "uploaded object %q does not exist", sess.ObjectKey)
		}
		return openapi.InternalError("failed to verify uploaded object: %v", err)
	}
	switch sess.Kind {
	case KindVideo:
		v, err := s.store.GetVideo(ctx, sess.TenantID, sess.ID)
		if err != nil {
			return err
		}
		if v.Status != StatusUploading {
			return nil // already finalized
		}
		v.SourceKey, v.SourceSize, v.SourceETag, v.Status = sess.ObjectKey, info.Size, info.ETag, StatusNormal
		if err := s.store.UpdateVideo(ctx, v); err != nil {
			return err
		}
		if err := s.store.SetUploadSessionStatus(ctx, sess.ID, "Completed"); err != nil {
			return err
		}
		s.afterVideoUploaded(ctx, st, v)
	case KindImage:
		im, err := s.store.GetImage(ctx, sess.TenantID, sess.ID)
		if err != nil {
			return err
		}
		im.Size = info.Size
		im.Width, im.Height = imageDimensions(ctx, store, sess.Bucket, sess.ObjectKey)
		if err := s.store.UpdateImage(ctx, im); err != nil {
			return err
		}
		if err := s.store.SetUploadSessionStatus(ctx, sess.ID, "Completed"); err != nil {
			return err
		}
		s.emit(ctx, sess.TenantID, EventImageUploadComplete, map[string]any{
			"ImageId": im.ImageID, "Title": im.Title, "Size": im.Size, "Format": im.Format,
		})
	case KindAttached:
		f, err := s.store.GetAttachedFile(ctx, sess.TenantID, sess.ID)
		if err != nil {
			return err
		}
		f.Size, f.Status = info.Size, StatusNormal
		if err := s.store.UpdateAttachedFile(ctx, f); err != nil {
			return err
		}
		if err := s.store.SetUploadSessionStatus(ctx, sess.ID, "Completed"); err != nil {
			return err
		}
		s.emit(ctx, sess.TenantID, EventFileUploadComplete, map[string]any{
			"FileId": f.FileID, "VideoId": f.VideoID, "FileName": f.FileName, "Size": f.Size,
		})
	default:
		return openapi.InternalError("unknown upload kind %q", sess.Kind)
	}
	return nil
}

// imageDimensions reads the pixel size of a stored image (best effort).
func imageDimensions(ctx context.Context, store storage.Store, bucket, key string) (int, int) {
	rc, _, err := store.Get(ctx, bucket, key, storage.GetOptions{})
	if err != nil {
		return 0, 0
	}
	defer rc.Close()
	cfg, _, err := image.DecodeConfig(rc)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// afterVideoUploaded triggers media probing, optional transcoding and the
// upload callback.
func (s *Service) afterVideoUploaded(ctx context.Context, st *TenantSettings, v *Video) {
	userData, _ := json.Marshal(map[string]any{"vod": map[string]string{"kind": "mediainfo", "videoId": v.VideoID}})
	if _, err := s.mps.ForUser(v.TenantID).SubmitMediaInfo(ctx, v.Bucket, v.SourceKey, st.MPSPipelineID, string(userData)); err != nil {
		s.logger.Warn("vod: failed to submit media info job", "video_id", v.VideoID, "error", err)
	}
	s.emit(ctx, v.TenantID, EventUploadComplete, map[string]any{
		"VideoId": v.VideoID, "Title": v.Title, "Size": v.SourceSize, "Status": v.Status,
	})
	if v.TemplateGroupID != 0 {
		if _, err := s.SubmitTranscode(ctx, v.TenantID, v.VideoID, v.TemplateGroupID, TranscodeOptions{}); err != nil {
			s.logger.Warn("vod: automatic transcode failed", "video_id", v.VideoID, "error", err)
			now := time.Now()
			task := &TranscodeTask{
				TaskID: idgen.Hex(16), VideoID: v.VideoID, TenantID: v.TenantID, TemplateGroupID: v.TemplateGroupID,
				Status: TaskFail, ErrorCode: openapi.AsError(err).Code, ErrorMessage: err.Error(), FinishedAt: &now,
			}
			if e := s.store.CreateTranscodeTask(ctx, task); e != nil {
				s.logger.Error("vod: failed to record failed transcode task", "video_id", v.VideoID, "error", e)
			}
		}
	}
}

// ---------------------------------------------------------------- videos

func (s *Service) GetVideo(ctx context.Context, tenantID int64, videoID string) (*Video, error) {
	return s.store.GetVideo(ctx, tenantID, videoID)
}

func (s *Service) ListVideos(ctx context.Context, tenantID int64, f VideoFilter, pageNo, pageSize int) ([]Video, int64, error) {
	return s.store.ListVideos(ctx, tenantID, f, pageNo, pageSize)
}

// UpdateVideoInput carries the mutable fields of a video.
type UpdateVideoInput struct {
	Title       string
	Description string
	CategoryID  *int64
	Tags        *string
	CoverURL    *string
}

func (s *Service) UpdateVideo(ctx context.Context, tenantID int64, videoID string, in UpdateVideoInput) (*Video, error) {
	v, err := s.store.GetVideo(ctx, tenantID, videoID)
	if err != nil {
		return nil, err
	}
	if in.Title != "" {
		v.Title = in.Title
	}
	if in.Description != "" {
		v.Description = in.Description
	}
	if in.CategoryID != nil {
		if *in.CategoryID != 0 {
			if _, err := s.store.GetCategory(ctx, tenantID, *in.CategoryID); err != nil {
				return nil, err
			}
		}
		v.CategoryID = *in.CategoryID
	}
	if in.Tags != nil {
		v.Tags = parseTags(*in.Tags)
	}
	if in.CoverURL != nil {
		v.CoverKey = *in.CoverURL
	}
	if err := s.store.UpdateVideo(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

// DeleteVideo soft deletes a video and removes its objects from storage.
func (s *Service) DeleteVideo(ctx context.Context, tenantID int64, videoID string) error {
	v, err := s.store.GetVideo(ctx, tenantID, videoID)
	if err != nil {
		return err
	}
	if err := s.store.SoftDeleteVideo(ctx, tenantID, videoID); err != nil {
		return err
	}
	st, err := s.store.GetSettings(ctx, tenantID)
	if err != nil {
		return nil
	}
	store, err := s.objectStore(st)
	if err != nil {
		return nil
	}
	keys, _ := s.store.ListStreamKeys(ctx, tenantID, videoID)
	keys = append(keys, v.SourceKey)
	if v.CoverKey != "" {
		keys = append(keys, v.CoverKey)
	}
	for _, k := range keys {
		if k == "" {
			continue
		}
		if err := store.Delete(ctx, v.Bucket, k); err != nil && !errors.Is(err, storage.ErrNotFound) {
			s.logger.Warn("vod: failed to delete object", "bucket", v.Bucket, "key", k, "error", err)
		}
	}
	// HLS packages leave segment files behind; remove the whole prefix.
	_ = deletePrefix(ctx, store, v.Bucket, "video/"+videoID+"/")
	return s.store.DeleteStreams(ctx, tenantID, videoID)
}

func deletePrefix(ctx context.Context, store storage.Store, bucket, prefix string) error {
	objs, err := store.List(ctx, bucket, prefix, 0)
	if err != nil {
		return err
	}
	for _, o := range objs {
		if err := store.Delete(ctx, bucket, o.Key); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- DTOs

// SourceInfo describes the source file of a video (Alibaba Cloud VOD shape).
type SourceInfo struct {
	SourceType       string           `json:"SourceType"`
	SourceLocation   string           `json:"SourceLocation"`
	SourceCover      string           `json:"SourceCover"`
	SourceDuration   string           `json:"SourceDuration"`
	SourceSize       int64            `json:"SourceSize"`
	SourceFormat     string           `json:"SourceFormat"`
	SourceBitrate    string           `json:"SourceBitrate"`
	SourceWidth      string           `json:"SourceWidth"`
	SourceHeight     string           `json:"SourceHeight"`
	SourceFPS        string           `json:"SourceFPS"`
	SourceStreamInfo []map[string]any `json:"SourceStreamInfo"`
}

// VideoDTO is the API representation of a video.
type VideoDTO struct {
	VideoID          string      `json:"VideoId"`
	Title            string      `json:"Title"`
	Description      string      `json:"Description"`
	CategoryID       int64       `json:"CategoryId"`
	CategoryName     string      `json:"CategoryName,omitempty"`
	Tags             string      `json:"Tags"`
	Status           string      `json:"Status"`
	CreationTime     time.Time   `json:"CreationTime"`
	ModificationTime time.Time   `json:"ModificationTime"`
	CoverURL         string      `json:"CoverURL"`
	Duration         string      `json:"Duration"`
	MediaType        string      `json:"MediaType"`
	SourceInfo       *SourceInfo `json:"SourceInfo,omitempty"`
}

func (s *Service) videoDTO(ctx context.Context, v *Video, withSource bool) VideoDTO {
	dto := VideoDTO{
		VideoID: v.VideoID, Title: v.Title, Description: v.Description, CategoryID: v.CategoryID,
		CategoryName: s.categoryName(ctx, v.TenantID, v.CategoryID), Tags: strings.Join(v.Tags, ","),
		Status: v.Status, CreationTime: v.CreatedAt, ModificationTime: v.UpdatedAt,
		Duration: strconv.FormatFloat(v.Duration, 'f', -1, 64), MediaType: "video",
	}
	dto.CoverURL = s.assetURL(ctx, v.TenantID, v.CoverKey)
	if withSource {
		si := &SourceInfo{
			SourceType: "oss", SourceLocation: v.Bucket + "/" + v.SourceKey, SourceCover: dto.CoverURL,
			SourceDuration: dto.Duration, SourceSize: v.SourceSize, SourceFormat: extOf(v.SourceKey),
			SourceStreamInfo: []map[string]any{},
		}
		if mi := v.MediaInfo; mi != nil {
			si.SourceBitrate = mi.Format.Bitrate
			if vs := mi.FirstVideo(); vs != nil {
				si.SourceWidth, si.SourceHeight, si.SourceFPS = vs.Width, vs.Height, vs.Fps
			}
			for _, vs := range mi.Streams.VideoStreamList {
				si.SourceStreamInfo = append(si.SourceStreamInfo, map[string]any{
					"Type": "video", "Codec": vs.CodecName, "Bitrate": vs.Bitrate, "Language": vs.Language,
					"Width": vs.Width, "Height": vs.Height, "Fps": vs.Fps,
				})
			}
			for _, as := range mi.Streams.AudioStreamList {
				si.SourceStreamInfo = append(si.SourceStreamInfo, map[string]any{
					"Type": "audio", "Codec": as.CodecName, "Bitrate": as.Bitrate, "Language": as.Language,
				})
			}
		}
		dto.SourceInfo = si
	}
	return dto
}

// assetURL resolves an object key to a signed URL on the tenant's default
// playback domain ("" for an empty key).
func (s *Service) assetURL(ctx context.Context, tenantID int64, key string) string {
	if key == "" {
		return ""
	}
	if strings.HasPrefix(key, "http://") || strings.HasPrefix(key, "https://") {
		return key
	}
	d, err := s.playDomain(ctx, tenantID, "")
	if err != nil {
		return ""
	}
	return s.signedURL(ctx, tenantID, d, key, int64(s.cfg.Play.DefaultAuthTimeout.Seconds()))
}

func fmtFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
