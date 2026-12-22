package vod

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/secret"
)

// Store is the persistence layer of the VOD control plane.
type Store struct {
	db  *sql.DB
	box *secret.Box
}

func NewStore(d *sql.DB, box *secret.Box) *Store { return &Store{db: d, box: box} }

type rowScanner interface{ Scan(dest ...any) error }

func isUnique(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique")
}

func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func parseJSON[T any](s string, def T) T {
	if s == "" {
		return def
	}
	var v T
	if json.Unmarshal([]byte(s), &v) != nil {
		return def
	}
	return v
}

func clampPage(pageNo, pageSize int) (int, int) {
	if pageNo < 1 {
		pageNo = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	return pageNo, pageSize
}

func notFound(code, format string, args ...any) error {
	return openapi.NotFound(code, format, args...)
}

// ---------------------------------------------------------------- tenant settings

const settingsCols = `tenant_id, bucket, store, mps_pipeline_id, quota_storage_bytes, quota_transcode_seconds,
	play_key_cipher, callback_url, callback_key_cipher, callback_events, created_at, updated_at`

func (s *Store) scanSettings(row rowScanner) (*TenantSettings, error) {
	var t TenantSettings
	var playKey, cbKey, events string
	var created, updated int64
	if err := row.Scan(&t.TenantID, &t.Bucket, &t.Store, &t.MPSPipelineID, &t.QuotaStorageBytes, &t.QuotaTranscodeSeconds,
		&playKey, &t.CallbackURL, &cbKey, &events, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("EntityNotExists.User", "user settings do not exist")
		}
		return nil, err
	}
	t.PlayKey, _ = s.box.Decrypt(playKey)
	t.CallbackKey, _ = s.box.Decrypt(cbKey)
	t.CallbackEvents = parseJSON(events, []string{})
	t.CreatedAt, t.UpdatedAt = db.Time(created), db.Time(updated)
	return &t, nil
}

func (s *Store) GetSettings(ctx context.Context, tenantID int64) (*TenantSettings, error) {
	return s.scanSettings(s.db.QueryRowContext(ctx, `SELECT `+settingsCols+` FROM vod_tenant_settings WHERE tenant_id = ?`, tenantID))
}

func (s *Store) ListTenantIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tenant_id FROM vod_tenant_settings ORDER BY tenant_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// UpsertSettings creates or replaces the settings row (secrets are encrypted).
func (s *Store) UpsertSettings(ctx context.Context, t *TenantSettings) error {
	now := db.Now()
	playKey, err := s.box.Encrypt(t.PlayKey)
	if err != nil {
		return err
	}
	cbKey, err := s.box.Encrypt(t.CallbackKey)
	if err != nil {
		return err
	}
	var existing int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_tenant_settings WHERE tenant_id = ?`, t.TenantID).Scan(&existing); err != nil {
		return err
	}
	if existing == 0 {
		_, err = s.db.ExecContext(ctx, `INSERT INTO vod_tenant_settings(`+settingsCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.TenantID, t.Bucket, t.Store, t.MPSPipelineID, t.QuotaStorageBytes, t.QuotaTranscodeSeconds,
			playKey, t.CallbackURL, cbKey, jsonString(t.CallbackEvents), now, now)
	} else {
		_, err = s.db.ExecContext(ctx, `UPDATE vod_tenant_settings SET bucket = ?, store = ?, mps_pipeline_id = ?,
			quota_storage_bytes = ?, quota_transcode_seconds = ?, play_key_cipher = ?, callback_url = ?, callback_key_cipher = ?,
			callback_events = ?, updated_at = ? WHERE tenant_id = ?`,
			t.Bucket, t.Store, t.MPSPipelineID, t.QuotaStorageBytes, t.QuotaTranscodeSeconds,
			playKey, t.CallbackURL, cbKey, jsonString(t.CallbackEvents), now, t.TenantID)
	}
	if err != nil {
		return err
	}
	t.CreatedAt, t.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) SetMPSPipeline(ctx context.Context, tenantID, pipelineID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vod_tenant_settings SET mps_pipeline_id = ?, updated_at = ? WHERE tenant_id = ?`,
		pipelineID, db.Now(), tenantID)
	return err
}

// ---------------------------------------------------------------- categories

const categoryCols = `id, tenant_id, parent_id, name, level, sort, created_at, updated_at`

func scanCategory(row rowScanner) (Category, error) {
	var c Category
	var created, updated int64
	if err := row.Scan(&c.ID, &c.TenantID, &c.ParentID, &c.Name, &c.Level, &c.Sort, &created, &updated); err != nil {
		return c, err
	}
	c.CreatedAt, c.UpdatedAt = db.Time(created), db.Time(updated)
	return c, nil
}

func (s *Store) CreateCategory(ctx context.Context, c *Category) error {
	now := db.Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO vod_categories(tenant_id, parent_id, name, level, sort, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)`, c.TenantID, c.ParentID, c.Name, c.Level, c.Sort, now, now)
	if err != nil {
		return err
	}
	c.ID, _ = res.LastInsertId()
	c.CreatedAt, c.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) GetCategory(ctx context.Context, tenantID, id int64) (*Category, error) {
	c, err := scanCategory(s.db.QueryRowContext(ctx, `SELECT `+categoryCols+` FROM vod_categories WHERE id = ? AND tenant_id = ?`, id, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidCategoryId.NotFound", "category %d does not exist", id)
		}
		return nil, err
	}
	return &c, nil
}

func (s *Store) ListCategories(ctx context.Context, tenantID, parentID int64) ([]Category, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+categoryCols+` FROM vod_categories WHERE tenant_id = ? AND parent_id = ? ORDER BY sort, id`,
		tenantID, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Category
	for rows.Next() {
		c, err := scanCategory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListAllCategories(ctx context.Context, tenantID int64) ([]Category, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+categoryCols+` FROM vod_categories WHERE tenant_id = ? ORDER BY level, sort, id`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Category
	for rows.Next() {
		c, err := scanCategory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) UpdateCategory(ctx context.Context, c *Category) error {
	res, err := s.db.ExecContext(ctx, `UPDATE vod_categories SET name = COALESCE(NULLIF(?, ''), name), sort = ?, updated_at = ?
		WHERE id = ? AND tenant_id = ?`, c.Name, c.Sort, db.Now(), c.ID, c.TenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidCategoryId.NotFound", "category %d does not exist", c.ID)
	}
	return nil
}

func (s *Store) DeleteCategory(ctx context.Context, tenantID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM vod_categories WHERE id = ? AND tenant_id = ?`, id, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidCategoryId.NotFound", "category %d does not exist", id)
	}
	return nil
}

func (s *Store) CountCategoryChildren(ctx context.Context, tenantID, id int64) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_categories WHERE tenant_id = ? AND parent_id = ?`, tenantID, id).Scan(&n)
	return n, err
}

func (s *Store) CountCategoryVideos(ctx context.Context, tenantID, id int64) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_videos WHERE tenant_id = ? AND category_id = ? AND deleted_at = 0`, tenantID, id).Scan(&n)
	return n, err
}

// ---------------------------------------------------------------- videos

const videoCols = `video_id, tenant_id, title, description, category_id, tags, status, cover_url, duration, media_info,
	storage_bucket, source_key, source_size, source_etag, template_group_id, workflow_id, user_data, created_at, updated_at`

func scanVideo(row rowScanner) (*Video, error) {
	var v Video
	var tags, mediaInfo string
	var created, updated int64
	if err := row.Scan(&v.VideoID, &v.TenantID, &v.Title, &v.Description, &v.CategoryID, &tags, &v.Status, &v.CoverKey,
		&v.Duration, &mediaInfo, &v.Bucket, &v.SourceKey, &v.SourceSize, &v.SourceETag, &v.TemplateGroupID, &v.WorkflowID,
		&v.UserData, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	v.Tags = parseJSON(tags, []string{})
	if mediaInfo != "" {
		var mi ffmpeg.MediaInfo
		if json.Unmarshal([]byte(mediaInfo), &mi) == nil {
			v.MediaInfo = &mi
		}
	}
	v.CreatedAt, v.UpdatedAt = db.Time(created), db.Time(updated)
	return &v, nil
}

func (s *Store) CreateVideo(ctx context.Context, v *Video) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_videos(`+videoCols+`, deleted_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		v.VideoID, v.TenantID, v.Title, v.Description, v.CategoryID, jsonString(v.Tags), v.Status, v.CoverKey, v.Duration,
		"", v.Bucket, v.SourceKey, v.SourceSize, v.SourceETag, v.TemplateGroupID, v.WorkflowID, v.UserData, now, now)
	if err != nil {
		return err
	}
	v.CreatedAt, v.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) GetVideo(ctx context.Context, tenantID int64, videoID string) (*Video, error) {
	v, err := scanVideo(s.db.QueryRowContext(ctx, `SELECT `+videoCols+` FROM vod_videos WHERE video_id = ? AND tenant_id = ? AND deleted_at = 0`,
		videoID, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidVideo.NotFound", "video %q does not exist", videoID)
		}
		return nil, err
	}
	return v, nil
}

// VideoFilter filters video listings.
type VideoFilter struct {
	Status     string
	CategoryID int64
	Keyword    string
	StartTime  time.Time
	EndTime    time.Time
	Asc        bool
}

func (s *Store) ListVideos(ctx context.Context, tenantID int64, f VideoFilter, pageNo, pageSize int) ([]Video, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `tenant_id = ? AND deleted_at = 0`
	args := []any{tenantID}
	if f.Status != "" {
		where += ` AND status = ?`
		args = append(args, f.Status)
	}
	if f.CategoryID > 0 {
		where += ` AND category_id = ?`
		args = append(args, f.CategoryID)
	}
	if f.Keyword != "" {
		where += ` AND (title LIKE ? OR description LIKE ? OR tags LIKE ?)`
		kw := "%" + f.Keyword + "%"
		args = append(args, kw, kw, kw)
	}
	if !f.StartTime.IsZero() {
		where += ` AND created_at >= ?`
		args = append(args, f.StartTime.UnixMilli())
	}
	if !f.EndTime.IsZero() {
		where += ` AND created_at <= ?`
		args = append(args, f.EndTime.UnixMilli())
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_videos WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := `created_at DESC`
	if f.Asc {
		order = `created_at ASC`
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+videoCols+` FROM vod_videos WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Video
	for rows.Next() {
		v, err := scanVideo(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *v)
	}
	return out, total, rows.Err()
}

func (s *Store) UpdateVideo(ctx context.Context, v *Video) error {
	mediaInfo := ""
	if v.MediaInfo != nil {
		mediaInfo = jsonString(v.MediaInfo)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE vod_videos SET title = ?, description = ?, category_id = ?, tags = ?, status = ?,
		cover_url = ?, duration = ?, media_info = COALESCE(NULLIF(?, ''), media_info), source_key = ?, source_size = ?, source_etag = ?,
		updated_at = ? WHERE video_id = ? AND tenant_id = ? AND deleted_at = 0`,
		v.Title, v.Description, v.CategoryID, jsonString(v.Tags), v.Status, v.CoverKey, v.Duration, mediaInfo,
		v.SourceKey, v.SourceSize, v.SourceETag, db.Now(), v.VideoID, v.TenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidVideo.NotFound", "video %q does not exist", v.VideoID)
	}
	return nil
}

// UpdateVideoStatus changes only the status.
func (s *Store) UpdateVideoStatus(ctx context.Context, tenantID int64, videoID, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vod_videos SET status = ?, updated_at = ? WHERE video_id = ? AND tenant_id = ? AND deleted_at = 0`,
		status, db.Now(), videoID, tenantID)
	return err
}

// UpdateVideoMediaInfo stores probe results.
func (s *Store) UpdateVideoMediaInfo(ctx context.Context, tenantID int64, videoID string, mi *ffmpeg.MediaInfo, duration float64) error {
	info := ""
	if mi != nil {
		info = jsonString(mi)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE vod_videos SET media_info = COALESCE(NULLIF(?, ''), media_info),
		duration = CASE WHEN ? > 0 THEN ? ELSE duration END, updated_at = ? WHERE video_id = ? AND tenant_id = ?`,
		info, duration, duration, db.Now(), videoID, tenantID)
	return err
}

func (s *Store) SetVideoCover(ctx context.Context, tenantID int64, videoID, coverKey string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vod_videos SET cover_url = ?, updated_at = ? WHERE video_id = ? AND tenant_id = ?`,
		coverKey, db.Now(), videoID, tenantID)
	return err
}

func (s *Store) SoftDeleteVideo(ctx context.Context, tenantID int64, videoID string) error {
	now := db.Now()
	res, err := s.db.ExecContext(ctx, `UPDATE vod_videos SET status = ?, deleted_at = ?, updated_at = ? WHERE video_id = ? AND tenant_id = ? AND deleted_at = 0`,
		StatusDeleted, now, now, videoID, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidVideo.NotFound", "video %q does not exist", videoID)
	}
	return nil
}

// ---------------------------------------------------------------- streams

const streamCols = `id, video_id, tenant_id, task_id, job_id, definition, format, codec, width, height, fps, bitrate,
	duration, size, object_key, master_key, encrypt, status, created_at, updated_at`

func scanStream(row rowScanner) (Stream, error) {
	var st Stream
	var encrypt int
	var created, updated int64
	if err := row.Scan(&st.ID, &st.VideoID, &st.TenantID, &st.TaskID, &st.JobID, &st.Definition, &st.Format, &st.Codec,
		&st.Width, &st.Height, &st.FPS, &st.Bitrate, &st.Duration, &st.Size, &st.ObjectKey, &st.MasterKey, &encrypt,
		&st.Status, &created, &updated); err != nil {
		return st, err
	}
	st.Encrypt = encrypt != 0
	st.CreatedAt, st.UpdatedAt = db.Time(created), db.Time(updated)
	return st, nil
}

// ReplaceStreams stores the renditions of a finished task, replacing earlier
// renditions with the same definition and format.
func (s *Store) ReplaceStreams(ctx context.Context, tenantID int64, videoID string, streams []Stream) error {
	now := db.Now()
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		for _, st := range streams {
			if _, err := tx.ExecContext(ctx, `DELETE FROM vod_streams WHERE video_id = ? AND tenant_id = ? AND definition = ? AND format = ?`,
				videoID, tenantID, st.Definition, st.Format); err != nil {
				return err
			}
		}
		for _, st := range streams {
			enc := 0
			if st.Encrypt {
				enc = 1
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO vod_streams(`+streamCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				st.ID, st.VideoID, st.TenantID, st.TaskID, st.JobID, st.Definition, st.Format, st.Codec, st.Width, st.Height,
				st.FPS, st.Bitrate, st.Duration, st.Size, st.ObjectKey, st.MasterKey, enc, st.Status, now, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) ListStreams(ctx context.Context, tenantID int64, videoID string, onlySuccess bool) ([]Stream, error) {
	q := `SELECT ` + streamCols + ` FROM vod_streams WHERE video_id = ? AND tenant_id = ?`
	if onlySuccess {
		q += ` AND status = 'Success'`
	}
	q += ` ORDER BY bitrate DESC, created_at DESC`
	rows, err := s.db.QueryContext(ctx, q, videoID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stream
	for rows.Next() {
		st, err := scanStream(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) ListStreamKeys(ctx context.Context, tenantID int64, videoID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT object_key, master_key FROM vod_streams WHERE video_id = ? AND tenant_id = ?`, videoID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k, m string
		if err := rows.Scan(&k, &m); err != nil {
			return nil, err
		}
		out = append(out, k)
		if m != "" && m != k {
			out = append(out, m)
		}
	}
	return out, rows.Err()
}

func (s *Store) DeleteStreams(ctx context.Context, tenantID int64, videoID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM vod_streams WHERE video_id = ? AND tenant_id = ?`, videoID, tenantID)
	return err
}

// StorageBytes returns the total stored bytes of a tenant (sources, streams, images).
func (s *Store) StorageBytes(ctx context.Context, tenantID int64) (int64, error) {
	var total sql.NullFloat64
	err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT COALESCE(SUM(source_size), 0) FROM vod_videos WHERE tenant_id = ? AND deleted_at = 0) +
		(SELECT COALESCE(SUM(size), 0) FROM vod_streams WHERE tenant_id = ?) +
		(SELECT COALESCE(SUM(size), 0) FROM vod_images WHERE tenant_id = ? AND deleted_at = 0) +
		(SELECT COALESCE(SUM(size), 0) FROM vod_attached_files WHERE tenant_id = ?)`,
		tenantID, tenantID, tenantID, tenantID).Scan(&total)
	return int64(total.Float64), err
}

// ---------------------------------------------------------------- images

const imageCols = `image_id, tenant_id, title, description, category_id, tags, storage_bucket, object_key, size, width, height,
	format, created_at, updated_at`

func scanImage(row rowScanner) (*Image, error) {
	var im Image
	var tags string
	var created, updated int64
	if err := row.Scan(&im.ImageID, &im.TenantID, &im.Title, &im.Description, &im.CategoryID, &tags, &im.Bucket, &im.ObjectKey,
		&im.Size, &im.Width, &im.Height, &im.Format, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	im.Tags = parseJSON(tags, []string{})
	im.CreatedAt, im.UpdatedAt = db.Time(created), db.Time(updated)
	return &im, nil
}

func (s *Store) CreateImage(ctx context.Context, im *Image) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_images(`+imageCols+`, deleted_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		im.ImageID, im.TenantID, im.Title, im.Description, im.CategoryID, jsonString(im.Tags), im.Bucket, im.ObjectKey,
		im.Size, im.Width, im.Height, im.Format, now, now)
	if err != nil {
		return err
	}
	im.CreatedAt, im.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) GetImage(ctx context.Context, tenantID int64, imageID string) (*Image, error) {
	im, err := scanImage(s.db.QueryRowContext(ctx, `SELECT `+imageCols+` FROM vod_images WHERE image_id = ? AND tenant_id = ? AND deleted_at = 0`,
		imageID, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidImageId.NotFound", "image %q does not exist", imageID)
		}
		return nil, err
	}
	return im, nil
}

func (s *Store) ListImages(ctx context.Context, tenantID, categoryID int64, pageNo, pageSize int) ([]Image, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `tenant_id = ? AND deleted_at = 0`
	args := []any{tenantID}
	if categoryID > 0 {
		where += ` AND category_id = ?`
		args = append(args, categoryID)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_images WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+imageCols+` FROM vod_images WHERE `+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Image
	for rows.Next() {
		im, err := scanImage(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *im)
	}
	return out, total, rows.Err()
}

func (s *Store) UpdateImage(ctx context.Context, im *Image) error {
	res, err := s.db.ExecContext(ctx, `UPDATE vod_images SET title = ?, description = ?, category_id = ?, tags = ?, size = ?,
		width = ?, height = ?, format = ?, updated_at = ? WHERE image_id = ? AND tenant_id = ? AND deleted_at = 0`,
		im.Title, im.Description, im.CategoryID, jsonString(im.Tags), im.Size, im.Width, im.Height, im.Format, db.Now(),
		im.ImageID, im.TenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidImageId.NotFound", "image %q does not exist", im.ImageID)
	}
	return nil
}

func (s *Store) SoftDeleteImage(ctx context.Context, tenantID int64, imageID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE vod_images SET deleted_at = ?, updated_at = ? WHERE image_id = ? AND tenant_id = ? AND deleted_at = 0`,
		db.Now(), db.Now(), imageID, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidImageId.NotFound", "image %q does not exist", imageID)
	}
	return nil
}

// ---------------------------------------------------------------- attached files

const attachedCols = `file_id, tenant_id, video_id, title, file_name, file_ext, storage_bucket, object_key, size, status, created_at, updated_at`

func scanAttached(row rowScanner) (*AttachedFile, error) {
	var f AttachedFile
	var created, updated int64
	if err := row.Scan(&f.FileID, &f.TenantID, &f.VideoID, &f.Title, &f.FileName, &f.FileExt, &f.Bucket, &f.ObjectKey,
		&f.Size, &f.Status, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	f.CreatedAt, f.UpdatedAt = db.Time(created), db.Time(updated)
	return &f, nil
}

func (s *Store) CreateAttachedFile(ctx context.Context, f *AttachedFile) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_attached_files(`+attachedCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.FileID, f.TenantID, f.VideoID, f.Title, f.FileName, f.FileExt, f.Bucket, f.ObjectKey, f.Size, f.Status, now, now)
	if err != nil {
		return err
	}
	f.CreatedAt, f.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) GetAttachedFile(ctx context.Context, tenantID int64, fileID string) (*AttachedFile, error) {
	f, err := scanAttached(s.db.QueryRowContext(ctx, `SELECT `+attachedCols+` FROM vod_attached_files WHERE file_id = ? AND tenant_id = ?`,
		fileID, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidFileId.NotFound", "attached file %q does not exist", fileID)
		}
		return nil, err
	}
	return f, nil
}

func (s *Store) ListAttachedFiles(ctx context.Context, tenantID int64, videoID string, pageNo, pageSize int) ([]AttachedFile, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `tenant_id = ?`
	args := []any{tenantID}
	if videoID != "" {
		where += ` AND video_id = ?`
		args = append(args, videoID)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_attached_files WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+attachedCols+` FROM vod_attached_files WHERE `+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []AttachedFile
	for rows.Next() {
		f, err := scanAttached(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *f)
	}
	return out, total, rows.Err()
}

func (s *Store) UpdateAttachedFile(ctx context.Context, f *AttachedFile) error {
	res, err := s.db.ExecContext(ctx, `UPDATE vod_attached_files SET title = ?, video_id = ?, size = ?, status = ?, updated_at = ?
		WHERE file_id = ? AND tenant_id = ?`, f.Title, f.VideoID, f.Size, f.Status, db.Now(), f.FileID, f.TenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidFileId.NotFound", "attached file %q does not exist", f.FileID)
	}
	return nil
}

func (s *Store) DeleteAttachedFile(ctx context.Context, tenantID int64, fileID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM vod_attached_files WHERE file_id = ? AND tenant_id = ?`, fileID, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidFileId.NotFound", "attached file %q does not exist", fileID)
	}
	return nil
}

// ---------------------------------------------------------------- upload sessions

func (s *Store) CreateUploadSession(ctx context.Context, u *UploadSession) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_upload_sessions(id, kind, tenant_id, token_hash, storage_bucket, object_key,
		expected_size, status, expires_at, created_at, updated_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.Kind, u.TenantID, u.TokenHash, u.Bucket, u.ObjectKey, u.ExpectedSize, u.Status, u.ExpiresAt.UnixMilli(), now, now)
	if err != nil {
		return err
	}
	u.CreatedAt = db.Time(now)
	return nil
}

func (s *Store) GetUploadSession(ctx context.Context, id string) (*UploadSession, error) {
	var u UploadSession
	var expires, created int64
	err := s.db.QueryRowContext(ctx, `SELECT id, kind, tenant_id, token_hash, storage_bucket, object_key, expected_size, status,
		expires_at, created_at FROM vod_upload_sessions WHERE id = ?`, id).
		Scan(&u.ID, &u.Kind, &u.TenantID, &u.TokenHash, &u.Bucket, &u.ObjectKey, &u.ExpectedSize, &u.Status, &expires, &created)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidUploadId.NotFound", "upload %q does not exist", id)
		}
		return nil, err
	}
	u.ExpiresAt, u.CreatedAt = db.Time(expires), db.Time(created)
	return &u, nil
}

func (s *Store) SetUploadSessionStatus(ctx context.Context, id, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vod_upload_sessions SET status = ?, updated_at = ? WHERE id = ?`, status, db.Now(), id)
	return err
}

// ---------------------------------------------------------------- URL upload jobs

const urlJobCols = `job_id, tenant_id, source_url, file_name, video_id, title, category_id, tags, description, cover_url,
	template_group_id, user_data, status, code, message, created_at, updated_at`

func scanURLJob(row rowScanner) (*URLUploadJob, error) {
	var j URLUploadJob
	var tags string
	var created, updated int64
	if err := row.Scan(&j.JobID, &j.TenantID, &j.SourceURL, &j.FileName, &j.VideoID, &j.Title, &j.CategoryID, &tags, &j.Description,
		&j.CoverURL, &j.TemplateGroupID, &j.UserData, &j.Status, &j.Code, &j.Message, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	j.Tags = parseJSON(tags, []string{})
	j.CreatedAt, j.UpdatedAt = db.Time(created), db.Time(updated)
	return &j, nil
}

func (s *Store) CreateURLUploadJob(ctx context.Context, j *URLUploadJob) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_url_upload_jobs(`+urlJobCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.JobID, j.TenantID, j.SourceURL, j.FileName, j.VideoID, j.Title, j.CategoryID, jsonString(j.Tags), j.Description, j.CoverURL,
		j.TemplateGroupID, j.UserData, j.Status, j.Code, j.Message, now, now)
	if err != nil {
		return err
	}
	j.CreatedAt, j.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) GetURLUploadJob(ctx context.Context, tenantID int64, jobID string) (*URLUploadJob, error) {
	j, err := scanURLJob(s.db.QueryRowContext(ctx, `SELECT `+urlJobCols+` FROM vod_url_upload_jobs WHERE job_id = ? AND tenant_id = ?`, jobID, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidUploadJobId.NotFound", "upload job %q does not exist", jobID)
		}
		return nil, err
	}
	return j, nil
}

func (s *Store) ListPendingURLUploadJobs(ctx context.Context, limit int) ([]URLUploadJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+urlJobCols+` FROM vod_url_upload_jobs WHERE status = 'Pending' ORDER BY created_at LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []URLUploadJob
	for rows.Next() {
		j, err := scanURLJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

// ClaimURLUploadJob marks a pending pull job as processing. It reports
// false when another worker claimed it first.
func (s *Store) ClaimURLUploadJob(ctx context.Context, jobID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE vod_url_upload_jobs SET status = 'Processing', updated_at = ? WHERE job_id = ? AND status = 'Pending'`,
		db.Now(), jobID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) UpdateURLUploadJob(ctx context.Context, j *URLUploadJob) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vod_url_upload_jobs SET video_id = ?, status = ?, code = ?, message = ?, updated_at = ? WHERE job_id = ?`,
		j.VideoID, j.Status, j.Code, j.Message, db.Now(), j.JobID)
	return err
}

// ---------------------------------------------------------------- template groups & watermarks

const groupCols = `id, tenant_id, name, is_default, templates, created_at, updated_at`

func scanGroup(row rowScanner) (*TemplateGroup, error) {
	var g TemplateGroup
	var isDefault int
	var templates string
	var created, updated int64
	if err := row.Scan(&g.ID, &g.TenantID, &g.Name, &isDefault, &templates, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	g.IsDefault = isDefault != 0
	g.Templates = parseJSON(templates, []GroupTemplate{})
	g.CreatedAt, g.UpdatedAt = db.Time(created), db.Time(updated)
	return &g, nil
}

func (s *Store) CreateTemplateGroup(ctx context.Context, g *TemplateGroup) error {
	now := db.Now()
	isDefault := 0
	if g.IsDefault {
		isDefault = 1
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO vod_transcode_template_groups(tenant_id, name, is_default, templates, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?)`, g.TenantID, g.Name, isDefault, jsonString(g.Templates), now, now)
	if err != nil {
		return err
	}
	g.ID, _ = res.LastInsertId()
	g.CreatedAt, g.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) GetTemplateGroup(ctx context.Context, tenantID, id int64) (*TemplateGroup, error) {
	g, err := scanGroup(s.db.QueryRowContext(ctx, `SELECT `+groupCols+` FROM vod_transcode_template_groups WHERE id = ? AND tenant_id = ?`, id, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidTranscodeTemplateGroupId.NotFound", "template group %d does not exist", id)
		}
		return nil, err
	}
	return g, nil
}

// FindTemplateGroupByName returns the group with the given name, or nil.
func (s *Store) FindTemplateGroupByName(ctx context.Context, tenantID int64, name string) (*TemplateGroup, error) {
	g, err := scanGroup(s.db.QueryRowContext(ctx, `SELECT `+groupCols+` FROM vod_transcode_template_groups WHERE tenant_id = ? AND name = ? ORDER BY id LIMIT 1`,
		tenantID, name))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return g, nil
}

func (s *Store) GetDefaultTemplateGroup(ctx context.Context, tenantID int64) (*TemplateGroup, error) {
	g, err := scanGroup(s.db.QueryRowContext(ctx, `SELECT `+groupCols+` FROM vod_transcode_template_groups WHERE tenant_id = ? AND is_default = 1 ORDER BY id LIMIT 1`, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return g, nil
}

func (s *Store) ListTemplateGroups(ctx context.Context, tenantID int64, pageNo, pageSize int) ([]TemplateGroup, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_transcode_template_groups WHERE tenant_id = ?`, tenantID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+groupCols+` FROM vod_transcode_template_groups WHERE tenant_id = ? ORDER BY id LIMIT ? OFFSET ?`,
		tenantID, pageSize, (pageNo-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []TemplateGroup
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *g)
	}
	return out, total, rows.Err()
}

func (s *Store) UpdateTemplateGroup(ctx context.Context, g *TemplateGroup) error {
	isDefault := 0
	if g.IsDefault {
		isDefault = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE vod_transcode_template_groups SET name = ?, is_default = ?, templates = ?, updated_at = ?
		WHERE id = ? AND tenant_id = ?`, g.Name, isDefault, jsonString(g.Templates), db.Now(), g.ID, g.TenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidTranscodeTemplateGroupId.NotFound", "template group %d does not exist", g.ID)
	}
	return nil
}

func (s *Store) ClearDefaultTemplateGroups(ctx context.Context, tenantID, exceptID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vod_transcode_template_groups SET is_default = 0 WHERE tenant_id = ? AND id <> ?`, tenantID, exceptID)
	return err
}

func (s *Store) DeleteTemplateGroup(ctx context.Context, tenantID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM vod_transcode_template_groups WHERE id = ? AND tenant_id = ?`, id, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidTranscodeTemplateGroupId.NotFound", "template group %d does not exist", id)
	}
	return nil
}

const watermarkCols = `id, tenant_id, name, config, created_at, updated_at`

func scanWatermark(row rowScanner) (*Watermark, error) {
	var w Watermark
	var cfg string
	var created, updated int64
	if err := row.Scan(&w.ID, &w.TenantID, &w.Name, &cfg, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	_ = json.Unmarshal([]byte(cfg), &w.Config)
	w.CreatedAt, w.UpdatedAt = db.Time(created), db.Time(updated)
	return &w, nil
}

func (s *Store) CreateWatermark(ctx context.Context, w *Watermark) error {
	now := db.Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO vod_watermarks(tenant_id, name, config, created_at, updated_at) VALUES(?, ?, ?, ?, ?)`,
		w.TenantID, w.Name, jsonString(w.Config), now, now)
	if err != nil {
		return err
	}
	w.ID, _ = res.LastInsertId()
	w.CreatedAt, w.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) GetWatermark(ctx context.Context, tenantID, id int64) (*Watermark, error) {
	w, err := scanWatermark(s.db.QueryRowContext(ctx, `SELECT `+watermarkCols+` FROM vod_watermarks WHERE id = ? AND tenant_id = ?`, id, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidWatermarkId.NotFound", "watermark %d does not exist", id)
		}
		return nil, err
	}
	return w, nil
}

func (s *Store) ListWatermarks(ctx context.Context, tenantID int64, pageNo, pageSize int) ([]Watermark, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_watermarks WHERE tenant_id = ?`, tenantID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+watermarkCols+` FROM vod_watermarks WHERE tenant_id = ? ORDER BY id LIMIT ? OFFSET ?`,
		tenantID, pageSize, (pageNo-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Watermark
	for rows.Next() {
		w, err := scanWatermark(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *w)
	}
	return out, total, rows.Err()
}

func (s *Store) UpdateWatermark(ctx context.Context, w *Watermark) error {
	res, err := s.db.ExecContext(ctx, `UPDATE vod_watermarks SET name = ?, config = ?, updated_at = ? WHERE id = ? AND tenant_id = ?`,
		w.Name, jsonString(w.Config), db.Now(), w.ID, w.TenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidWatermarkId.NotFound", "watermark %d does not exist", w.ID)
	}
	return nil
}

func (s *Store) DeleteWatermark(ctx context.Context, tenantID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM vod_watermarks WHERE id = ? AND tenant_id = ?`, id, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidWatermarkId.NotFound", "watermark %d does not exist", id)
	}
	return nil
}

// ---------------------------------------------------------------- transcode tasks

const taskCols = `task_id, video_id, tenant_id, template_group_id, mps_job_id, status, streams, error_code, error_message,
	user_data, created_at, updated_at, finished_at`

func scanTask(row rowScanner) (*TranscodeTask, error) {
	var t TranscodeTask
	var streams string
	var created, updated, finished int64
	if err := row.Scan(&t.TaskID, &t.VideoID, &t.TenantID, &t.TemplateGroupID, &t.MPSJobID, &t.Status, &streams,
		&t.ErrorCode, &t.ErrorMessage, &t.UserData, &created, &updated, &finished); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	t.Streams = parseJSON(streams, []ExpectedStream{})
	t.CreatedAt, t.UpdatedAt = db.Time(created), db.Time(updated)
	if finished > 0 {
		f := db.Time(finished)
		t.FinishedAt = &f
	}
	return &t, nil
}

func (s *Store) CreateTranscodeTask(ctx context.Context, t *TranscodeTask) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_transcode_tasks(`+taskCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		t.TaskID, t.VideoID, t.TenantID, t.TemplateGroupID, t.MPSJobID, t.Status, jsonString(t.Streams), t.ErrorCode,
		t.ErrorMessage, t.UserData, now, now)
	if err != nil {
		return err
	}
	t.CreatedAt, t.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) GetTranscodeTask(ctx context.Context, tenantID int64, taskID string) (*TranscodeTask, error) {
	t, err := scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM vod_transcode_tasks WHERE task_id = ? AND tenant_id = ?`, taskID, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidTaskId.NotFound", "transcode task %q does not exist", taskID)
		}
		return nil, err
	}
	return t, nil
}

func (s *Store) GetTranscodeTaskByMPSJob(ctx context.Context, jobID string) (*TranscodeTask, error) {
	t, err := scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM vod_transcode_tasks WHERE mps_job_id = ?`, jobID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return t, nil
}

func (s *Store) ListTranscodeTasks(ctx context.Context, tenantID int64, videoID string, pageNo, pageSize int) ([]TranscodeTask, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `tenant_id = ?`
	args := []any{tenantID}
	if videoID != "" {
		where += ` AND video_id = ?`
		args = append(args, videoID)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_transcode_tasks WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+taskCols+` FROM vod_transcode_tasks WHERE `+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []TranscodeTask
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	return out, total, rows.Err()
}

// ListActiveTranscodeTasks returns unfinished tasks older than minAge (for reconciliation).
func (s *Store) ListActiveTranscodeTasks(ctx context.Context, minAge time.Duration, limit int) ([]TranscodeTask, error) {
	cutoff := time.Now().Add(-minAge).UnixMilli()
	rows, err := s.db.QueryContext(ctx, `SELECT `+taskCols+` FROM vod_transcode_tasks
		WHERE status IN ('Submitted', 'Processing') AND updated_at < ? AND mps_job_id <> '' ORDER BY updated_at LIMIT ?`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TranscodeTask
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTranscodeTask(ctx context.Context, t *TranscodeTask) error {
	finished := int64(0)
	if t.FinishedAt != nil {
		finished = t.FinishedAt.UnixMilli()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE vod_transcode_tasks SET status = ?, error_code = ?, error_message = ?, streams = ?,
		finished_at = ?, updated_at = ? WHERE task_id = ?`,
		t.Status, t.ErrorCode, t.ErrorMessage, jsonString(t.Streams), finished, db.Now(), t.TaskID)
	return err
}

// ---------------------------------------------------------------- snapshot jobs

const snapshotCols = `job_id, video_id, tenant_id, snapshot_type, config, mps_job_id, status, result, error_message, created_at, updated_at`

func scanSnapshotJob(row rowScanner) (*SnapshotJob, error) {
	var j SnapshotJob
	var created, updated int64
	if err := row.Scan(&j.JobID, &j.VideoID, &j.TenantID, &j.SnapshotType, &j.Config, &j.MPSJobID, &j.Status, &j.Result,
		&j.ErrorMessage, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	j.CreatedAt, j.UpdatedAt = db.Time(created), db.Time(updated)
	return &j, nil
}

func (s *Store) CreateSnapshotJob(ctx context.Context, j *SnapshotJob) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_snapshot_jobs(`+snapshotCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.JobID, j.VideoID, j.TenantID, j.SnapshotType, j.Config, j.MPSJobID, j.Status, j.Result, j.ErrorMessage, now, now)
	if err != nil {
		return err
	}
	j.CreatedAt, j.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) GetSnapshotJob(ctx context.Context, tenantID int64, jobID string) (*SnapshotJob, error) {
	j, err := scanSnapshotJob(s.db.QueryRowContext(ctx, `SELECT `+snapshotCols+` FROM vod_snapshot_jobs WHERE job_id = ? AND tenant_id = ?`, jobID, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidSnapshotJobId.NotFound", "snapshot job %q does not exist", jobID)
		}
		return nil, err
	}
	return j, nil
}

func (s *Store) GetSnapshotJobByMPSJob(ctx context.Context, mpsJobID string) (*SnapshotJob, error) {
	j, err := scanSnapshotJob(s.db.QueryRowContext(ctx, `SELECT `+snapshotCols+` FROM vod_snapshot_jobs WHERE mps_job_id = ?`, mpsJobID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return j, nil
}

func (s *Store) ListSnapshotJobs(ctx context.Context, tenantID int64, videoID string, pageNo, pageSize int) ([]SnapshotJob, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `tenant_id = ?`
	args := []any{tenantID}
	if videoID != "" {
		where += ` AND video_id = ?`
		args = append(args, videoID)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_snapshot_jobs WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+snapshotCols+` FROM vod_snapshot_jobs WHERE `+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []SnapshotJob
	for rows.Next() {
		j, err := scanSnapshotJob(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *j)
	}
	return out, total, rows.Err()
}

// ListActiveSnapshotJobs returns unfinished snapshot jobs older than minAge.
func (s *Store) ListActiveSnapshotJobs(ctx context.Context, minAge time.Duration, limit int) ([]SnapshotJob, error) {
	cutoff := time.Now().Add(-minAge).UnixMilli()
	rows, err := s.db.QueryContext(ctx, `SELECT `+snapshotCols+` FROM vod_snapshot_jobs
		WHERE status IN ('Submitted', 'Processing') AND updated_at < ? AND mps_job_id <> '' ORDER BY updated_at LIMIT ?`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SnapshotJob
	for rows.Next() {
		j, err := scanSnapshotJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (s *Store) UpdateSnapshotJob(ctx context.Context, j *SnapshotJob) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vod_snapshot_jobs SET status = ?, result = ?, error_message = ?, updated_at = ? WHERE job_id = ?`,
		j.Status, j.Result, j.ErrorMessage, db.Now(), j.JobID)
	return err
}

// ---------------------------------------------------------------- domains

const domainCols = `domain_name, tenant_id, cname, status, source_type, origin_address, description, created_at, updated_at`

func scanDomain(row rowScanner) (*Domain, error) {
	var d Domain
	var created, updated int64
	if err := row.Scan(&d.DomainName, &d.TenantID, &d.CNAME, &d.Status, &d.SourceType, &d.OriginAddress, &d.Description,
		&created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	d.CreatedAt, d.UpdatedAt = db.Time(created), db.Time(updated)
	return &d, nil
}

func (s *Store) CreateDomain(ctx context.Context, d *Domain) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_domains(`+domainCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.DomainName, d.TenantID, d.CNAME, d.Status, d.SourceType, d.OriginAddress, d.Description, now, now)
	if err != nil {
		if isUnique(err) {
			return openapi.Conflict("EntityAlreadyExists.Domain", "domain %q is already added", d.DomainName)
		}
		return err
	}
	d.CreatedAt, d.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) GetDomain(ctx context.Context, tenantID int64, name string) (*Domain, error) {
	d, err := scanDomain(s.db.QueryRowContext(ctx, `SELECT `+domainCols+` FROM vod_domains WHERE domain_name = ? AND tenant_id = ?`, name, tenantID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidDomainName.NotFound", "domain %q does not exist", name)
		}
		return nil, err
	}
	return d, nil
}

// GetDomainAny loads a domain regardless of owner (used by edge sync).
func (s *Store) GetDomainAny(ctx context.Context, name string) (*Domain, error) {
	d, err := scanDomain(s.db.QueryRowContext(ctx, `SELECT `+domainCols+` FROM vod_domains WHERE domain_name = ?`, name))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("InvalidDomainName.NotFound", "domain %q does not exist", name)
		}
		return nil, err
	}
	return d, nil
}

func (s *Store) ListDomains(ctx context.Context, tenantID int64, name, status string, pageNo, pageSize int) ([]Domain, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `tenant_id = ?`
	args := []any{tenantID}
	if name != "" {
		where += ` AND domain_name LIKE ?`
		args = append(args, "%"+name+"%")
	}
	if status != "" {
		where += ` AND status = ?`
		args = append(args, status)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_domains WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+domainCols+` FROM vod_domains WHERE `+where+` ORDER BY created_at LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Domain
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *d)
	}
	return out, total, rows.Err()
}

func (s *Store) ListAllDomains(ctx context.Context) ([]Domain, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+domainCols+` FROM vod_domains ORDER BY domain_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Domain
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (s *Store) UpdateDomain(ctx context.Context, d *Domain) error {
	res, err := s.db.ExecContext(ctx, `UPDATE vod_domains SET status = COALESCE(NULLIF(?, ''), status),
		source_type = COALESCE(NULLIF(?, ''), source_type), origin_address = ?, description = ?, updated_at = ?
		WHERE domain_name = ? AND tenant_id = ?`,
		d.Status, d.SourceType, d.OriginAddress, d.Description, db.Now(), d.DomainName, d.TenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("InvalidDomainName.NotFound", "domain %q does not exist", d.DomainName)
	}
	return nil
}

func (s *Store) DeleteDomain(ctx context.Context, tenantID int64, name string) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM vod_domains WHERE domain_name = ? AND tenant_id = ?`, name, tenantID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return notFound("InvalidDomainName.NotFound", "domain %q does not exist", name)
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM vod_domain_configs WHERE domain_name = ?`, name)
		return err
	})
}

// ---------------------------------------------------------------- domain configs

func (s *Store) SetDomainConfig(ctx context.Context, domainName, function, config string) error {
	now := db.Now()
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_domain_configs WHERE domain_name = ? AND function_name = ?`,
			domainName, function).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			_, err := tx.ExecContext(ctx, `INSERT INTO vod_domain_configs(domain_name, function_name, config, updated_at) VALUES(?, ?, ?, ?)`,
				domainName, function, config, now)
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE vod_domain_configs SET config = ?, updated_at = ? WHERE domain_name = ? AND function_name = ?`,
			config, now, domainName, function)
		return err
	})
}

func (s *Store) DeleteDomainConfig(ctx context.Context, domainName, function string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM vod_domain_configs WHERE domain_name = ? AND function_name = ?`, domainName, function)
	return err
}

func (s *Store) ListDomainConfigs(ctx context.Context, domainName string) ([]DomainConfig, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT domain_name, function_name, config, updated_at FROM vod_domain_configs WHERE domain_name = ? ORDER BY function_name`, domainName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DomainConfig
	for rows.Next() {
		var c DomainConfig
		var updated int64
		if err := rows.Scan(&c.DomainName, &c.FunctionName, &c.Config, &updated); err != nil {
			return nil, err
		}
		c.UpdatedAt = db.Time(updated)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- refresh / preload / edge tasks

func (s *Store) CreateRefreshTask(ctx context.Context, t *RefreshTask) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_refresh_tasks(task_id, tenant_id, task_type, domain_name, object_path, status, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`, t.TaskID, t.TenantID, t.TaskType, t.DomainName, t.ObjectPath, t.Status, now, now)
	if err != nil {
		return err
	}
	t.CreatedAt, t.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) ListRefreshTasks(ctx context.Context, tenantID int64, taskTypes []string, pageNo, pageSize int) ([]RefreshTask, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `tenant_id = ?`
	args := []any{tenantID}
	if len(taskTypes) > 0 {
		where += ` AND task_type IN (` + strings.TrimSuffix(strings.Repeat("?,", len(taskTypes)), ",") + `)`
		for _, t := range taskTypes {
			args = append(args, t)
		}
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_refresh_tasks WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, tenant_id, task_type, domain_name, object_path, status, created_at, updated_at
		FROM vod_refresh_tasks WHERE `+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []RefreshTask
	for rows.Next() {
		var t RefreshTask
		var created, updated int64
		if err := rows.Scan(&t.TaskID, &t.TenantID, &t.TaskType, &t.DomainName, &t.ObjectPath, &t.Status, &created, &updated); err != nil {
			return nil, 0, err
		}
		t.CreatedAt, t.UpdatedAt = db.Time(created), db.Time(updated)
		out = append(out, t)
	}
	return out, total, rows.Err()
}

func (s *Store) CreateEdgeTask(ctx context.Context, t *EdgeTask) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO vod_edge_tasks(refresh_task_id, task_type, domain_name, object_path, acked, created_at)
		VALUES(?, ?, ?, ?, 0, ?)`, t.RefreshTaskID, t.Type, t.DomainName, t.ObjectPath, db.Now())
	if err != nil {
		return err
	}
	t.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) ListPendingEdgeTasks(ctx context.Context, since int64, limit int) ([]EdgeTask, int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, refresh_task_id, task_type, domain_name, object_path FROM vod_edge_tasks
		WHERE id > ? AND acked = 0 ORDER BY id LIMIT ?`, since, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []EdgeTask
	var maxID int64
	for rows.Next() {
		var t EdgeTask
		if err := rows.Scan(&t.ID, &t.RefreshTaskID, &t.Type, &t.DomainName, &t.ObjectPath); err != nil {
			return nil, 0, err
		}
		if t.ID > maxID {
			maxID = t.ID
		}
		out = append(out, t)
	}
	return out, maxID, rows.Err()
}

func (s *Store) AckEdgeTasks(ctx context.Context, ids []int64) error {
	for _, id := range ids {
		if _, err := s.db.ExecContext(ctx, `UPDATE vod_edge_tasks SET acked = 1 WHERE id = ?`, id); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE vod_refresh_tasks SET status = 'Success', updated_at = ?
			WHERE task_id = (SELECT refresh_task_id FROM vod_edge_tasks WHERE id = ?)`, db.Now(), id); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- usage

// SetDomainUsage stores absolute hourly counters reported by an edge node.
func (s *Store) SetDomainUsage(ctx context.Context, u DomainUsage) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_domain_usage WHERE domain_name = ? AND hour_ts = ?`,
			u.DomainName, u.HourTs).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			_, err := tx.ExecContext(ctx, `INSERT INTO vod_domain_usage(domain_name, hour_ts, traffic_bytes, hit_bytes, requests) VALUES(?, ?, ?, ?, ?)`,
				u.DomainName, u.HourTs, u.TrafficBytes, u.HitBytes, u.Requests)
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE vod_domain_usage SET traffic_bytes = ?, hit_bytes = ?, requests = ? WHERE domain_name = ? AND hour_ts = ?`,
			u.TrafficBytes, u.HitBytes, u.Requests, u.DomainName, u.HourTs)
		return err
	})
}

func (s *Store) ListDomainUsage(ctx context.Context, domainName string, start, end time.Time) ([]DomainUsage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT domain_name, hour_ts, traffic_bytes, hit_bytes, requests FROM vod_domain_usage
		WHERE domain_name = ? AND hour_ts >= ? AND hour_ts <= ? ORDER BY hour_ts`,
		domainName, start.Unix(), end.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DomainUsage
	for rows.Next() {
		var u DomainUsage
		if err := rows.Scan(&u.DomainName, &u.HourTs, &u.TrafficBytes, &u.HitBytes, &u.Requests); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func today() string { return time.Now().UTC().Format("2006-01-02") }

// usageDelta carries the fields to change in a daily usage record; nil
// fields are left untouched, non-nil fields are added (or set for storage).
type usageDelta struct {
	Storage     *int64
	Transcode   *float64
	CDNTraffic  *int64
	CDNRequests *int64
}

// upsertUsage applies a delta to a daily usage record without relying on
// vendor specific upsert syntax.
func (s *Store) upsertUsage(ctx context.Context, tenantID int64, date string, d usageDelta) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		var storage, cdnTraffic, cdnRequests int64
		var transcode float64
		err := tx.QueryRowContext(ctx, `SELECT storage_bytes, transcode_seconds, cdn_traffic_bytes, cdn_requests
			FROM vod_usage_daily WHERE tenant_id = ? AND date = ?`, tenantID, date).
			Scan(&storage, &transcode, &cdnTraffic, &cdnRequests)
		exists := true
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			exists = false
		}
		if d.Storage != nil {
			storage = *d.Storage
		}
		if d.Transcode != nil {
			transcode += *d.Transcode
		}
		if d.CDNTraffic != nil {
			cdnTraffic = *d.CDNTraffic
		}
		if d.CDNRequests != nil {
			cdnRequests = *d.CDNRequests
		}
		if !exists {
			_, err = tx.ExecContext(ctx, `INSERT INTO vod_usage_daily(tenant_id, date, storage_bytes, transcode_seconds, cdn_traffic_bytes, cdn_requests)
				VALUES(?, ?, ?, ?, ?, ?)`, tenantID, date, storage, transcode, cdnTraffic, cdnRequests)
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE vod_usage_daily SET storage_bytes = ?, transcode_seconds = ?, cdn_traffic_bytes = ?, cdn_requests = ?
			WHERE tenant_id = ? AND date = ?`, storage, transcode, cdnTraffic, cdnRequests, tenantID, date)
		return err
	})
}

func (s *Store) AddTranscodeSeconds(ctx context.Context, tenantID int64, seconds float64) error {
	return s.upsertUsage(ctx, tenantID, today(), usageDelta{Transcode: &seconds})
}

func (s *Store) SetStorageBytes(ctx context.Context, tenantID int64, bytes int64) error {
	return s.upsertUsage(ctx, tenantID, today(), usageDelta{Storage: &bytes})
}

// MonthTranscodeSeconds sums the transcode seconds of the current month.
func (s *Store) MonthTranscodeSeconds(ctx context.Context, tenantID int64) (float64, error) {
	prefix := time.Now().UTC().Format("2006-01") + "%"
	var v sql.NullFloat64
	err := s.db.QueryRowContext(ctx, `SELECT SUM(transcode_seconds) FROM vod_usage_daily WHERE tenant_id = ? AND date LIKE ?`,
		tenantID, prefix).Scan(&v)
	return v.Float64, err
}

func (s *Store) ListUsage(ctx context.Context, tenantID int64, start, end time.Time) ([]UsageDaily, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tenant_id, date, storage_bytes, transcode_seconds, cdn_traffic_bytes, cdn_requests
		FROM vod_usage_daily WHERE tenant_id = ? AND date >= ? AND date <= ? ORDER BY date`,
		tenantID, start.UTC().Format("2006-01-02"), end.UTC().Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageDaily
	for rows.Next() {
		var u UsageDaily
		if err := rows.Scan(&u.TenantID, &u.Date, &u.StorageBytes, &u.TranscodeSeconds, &u.CDNTrafficBytes, &u.CDNRequests); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// RollUpCDNUsage recomputes the daily CDN totals of every tenant from the
// hourly counters reported by edge nodes.
func (s *Store) RollUpCDNUsage(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT d.tenant_id, u.hour_ts, u.traffic_bytes, u.requests
		FROM vod_domain_usage u JOIN vod_domains d ON d.domain_name = u.domain_name`)
	if err != nil {
		return err
	}
	type key struct {
		tenant int64
		date   string
	}
	agg := map[key]*usageDelta{}
	for rows.Next() {
		var tenant, hour, traffic, requests int64
		if err := rows.Scan(&tenant, &hour, &traffic, &requests); err != nil {
			rows.Close()
			return err
		}
		k := key{tenant, time.Unix(hour, 0).UTC().Format("2006-01-02")}
		d := agg[k]
		if d == nil {
			d = &usageDelta{CDNTraffic: new(int64), CDNRequests: new(int64)}
			agg[k] = d
		}
		*d.CDNTraffic += traffic
		*d.CDNRequests += requests
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for k, d := range agg {
		if err := s.upsertUsage(ctx, k.tenant, k.date, *d); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- callbacks

func (s *Store) EnqueueCallback(ctx context.Context, tenantID int64, eventType, payload string) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO vod_callbacks(tenant_id, event_type, payload, status, attempts, next_retry_at, last_error, created_at, updated_at)
		VALUES(?, ?, ?, 'Pending', 0, ?, '', ?, ?)`, tenantID, eventType, payload, now, now, now)
	return err
}

func (s *Store) DueCallbacks(ctx context.Context, limit int) ([]Callback, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, tenant_id, event_type, payload, status, attempts, next_retry_at, last_error, created_at
		FROM vod_callbacks WHERE status = 'Pending' AND next_retry_at <= ? ORDER BY id LIMIT ?`, db.Now(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Callback
	for rows.Next() {
		var c Callback
		var created int64
		if err := rows.Scan(&c.ID, &c.TenantID, &c.EventType, &c.Payload, &c.Status, &c.Attempts, &c.NextRetryAt, &c.LastError, &created); err != nil {
			return nil, err
		}
		c.CreatedAt = db.Time(created)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) MarkCallback(ctx context.Context, id int64, status string, attempts int, nextRetry int64, lastErr string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vod_callbacks SET status = ?, attempts = ?, next_retry_at = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		status, attempts, nextRetry, lastErr, db.Now(), id)
	return err
}

func (s *Store) CountCallbacks(ctx context.Context, status string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM vod_callbacks WHERE status = ?`, status).Scan(&n)
	return n, err
}
