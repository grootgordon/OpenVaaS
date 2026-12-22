package mps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// Store is the persistence layer of the MPS control plane.
type Store struct{ db *sql.DB }

func NewStore(d *sql.DB) *Store { return &Store{db: d} }

func isUnique(err error) bool { return db.IsUniqueViolation(err) }

func jsonString(v any) string {
	if v == nil {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// ---------------------------------------------------------------- buckets

const bucketCols = `tenant_id, name, kind, store, endpoint, region, access_key_id, secret_cipher, status,
	last_validated_at, created_at, updated_at`

func scanBucket(row interface{ Scan(...any) error }) (*Bucket, error) {
	var b Bucket
	var validated, created, updated int64
	err := row.Scan(&b.TenantID, &b.Name, &b.Kind, &b.Store, &b.Endpoint, &b.Region, &b.AccessKeyID,
		&b.SecretCipher, &b.Status, &validated, &created, &updated)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	if validated > 0 {
		t := db.Time(validated)
		b.LastValidatedAt = &t
	}
	b.CreatedAt, b.UpdatedAt = db.Time(created), db.Time(updated)
	return &b, nil
}

// CreateBucket inserts a registration. The key is (tenant, name): the same
// name in two tenants is two buckets.
func (s *Store) CreateBucket(ctx context.Context, b Bucket) error {
	now := db.Now()
	if b.Kind == "" {
		b.Kind = BucketKindPlatform
	}
	if b.Status == "" {
		b.Status = BucketActive
	}
	var validated int64
	if b.LastValidatedAt != nil {
		validated = b.LastValidatedAt.UnixMilli()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO mps_buckets(`+bucketCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.TenantID, b.Name, b.Kind, b.Store, b.Endpoint, b.Region, b.AccessKeyID, b.SecretCipher, b.Status,
		validated, now, now)
	if err != nil && isUnique(err) {
		return openapi.Conflict("EntityAlreadyExists.Bucket", "bucket %q is already registered", b.Name)
	}
	return err
}

// GetBucket returns the registration of one tenant. A name that is not
// registered for this tenant does not exist as far as the caller is
// concerned: cross-tenant access answers NotFound, never Forbidden.
func (s *Store) GetBucket(ctx context.Context, tenantID int64, name string) (*Bucket, error) {
	b, err := scanBucket(s.db.QueryRowContext(ctx, `SELECT `+bucketCols+` FROM mps_buckets WHERE tenant_id = ? AND name = ?`, tenantID, name))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, openapi.NotFound("InvalidBucket.NotFound", "bucket %q is not registered", name)
		}
		return nil, err
	}
	return b, nil
}

func (s *Store) ListBuckets(ctx context.Context, tenantID int64) ([]Bucket, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+bucketCols+` FROM mps_buckets WHERE tenant_id = ? ORDER BY name`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bucket
	for rows.Next() {
		b, err := scanBucket(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (s *Store) DeleteBucket(ctx context.Context, tenantID int64, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mps_buckets WHERE tenant_id = ? AND name = ?`, tenantID, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidBucket.NotFound", "bucket %q is not registered", name)
	}
	return nil
}

// UpdateBucketCredentials replaces the credentials of an own bucket.
func (s *Store) UpdateBucketCredentials(ctx context.Context, tenantID int64, name, accessKeyID, secretCipher string, validatedAt int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE mps_buckets SET access_key_id = ?, secret_cipher = ?, last_validated_at = ?, updated_at = ?
		WHERE tenant_id = ? AND name = ? AND kind = ?`,
		accessKeyID, secretCipher, validatedAt, db.Now(), tenantID, name, BucketKindOwn)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidBucket.NotFound", "bucket %q is not registered", name)
	}
	return nil
}

// MarkBucketValidated records a successful probe.
func (s *Store) MarkBucketValidated(ctx context.Context, tenantID int64, name string, at int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE mps_buckets SET last_validated_at = ?, updated_at = ? WHERE tenant_id = ? AND name = ?`,
		at, db.Now(), tenantID, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidBucket.NotFound", "bucket %q is not registered", name)
	}
	return nil
}

// SetBucketStatus enables or disables a bucket.
func (s *Store) SetBucketStatus(ctx context.Context, tenantID int64, name, status string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE mps_buckets SET status = ?, updated_at = ? WHERE tenant_id = ? AND name = ?`,
		status, db.Now(), tenantID, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidBucket.NotFound", "bucket %q is not registered", name)
	}
	return nil
}

// ---------------------------------------------------------------- templates

func templateTable(kind string) (string, error) {
	switch kind {
	case KindTranscode:
		return "mps_templates_transcode", nil
	case KindSnapshot:
		return "mps_templates_snapshot", nil
	case KindWatermark:
		return "mps_templates_watermark", nil
	}
	return "", fmt.Errorf("unknown template kind %q", kind)
}

func (s *Store) CreateTemplate(ctx context.Context, kind string, tenantID int64, name, config string) (*Template, error) {
	table, err := templateTable(kind)
	if err != nil {
		return nil, err
	}
	now := db.Now()
	res, err := s.db.ExecContext(ctx,
		fmt.Sprintf(`INSERT INTO %s(tenant_id, name, config, status, created_at, updated_at) VALUES(?, ?, ?, 'Normal', ?, ?)`, table),
		tenantID, name, config, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &Template{ID: id, TenantID: tenantID, Kind: kind, Name: name, Config: config, Status: "Normal",
		CreatedAt: db.Time(now), UpdatedAt: db.Time(now)}, nil
}

func (s *Store) UpdateTemplate(ctx context.Context, kind string, id, tenantID int64, name, config string) error {
	table, err := templateTable(kind)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		fmt.Sprintf(`UPDATE %s SET name = COALESCE(NULLIF(?, ''), name), config = COALESCE(NULLIF(?, ''), config), updated_at = ? WHERE id = ? AND tenant_id = ?`, table),
		name, config, db.Now(), id, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound(templateNotFoundCode(kind), "%s template %d does not exist", kind, id)
	}
	return nil
}

func templateNotFoundCode(kind string) string {
	switch kind {
	case KindTranscode:
		return "InvalidTemplateId.NotFound"
	case KindSnapshot:
		return "InvalidSnapshotTemplateId.NotFound"
	default:
		return "InvalidWatermarkTemplateId.NotFound"
	}
}

func (s *Store) DeleteTemplate(ctx context.Context, kind string, id, tenantID int64) error {
	table, err := templateTable(kind)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE id = ? AND tenant_id = ?`, table), id, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound(templateNotFoundCode(kind), "%s template %d does not exist", kind, id)
	}
	return nil
}

const templateCols = `id, tenant_id, name, config, status, created_at, updated_at`

func scanTemplate(row interface{ Scan(...any) error }) (*Template, error) {
	var t Template
	var created, updated int64
	if err := row.Scan(&t.ID, &t.TenantID, &t.Name, &t.Config, &t.Status, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	t.CreatedAt, t.UpdatedAt = db.Time(created), db.Time(updated)
	return &t, nil
}

// GetTemplate loads a template by id regardless of owner; callers must
// verify TenantID.
func (s *Store) GetTemplate(ctx context.Context, kind string, id int64) (*Template, error) {
	table, err := templateTable(kind)
	if err != nil {
		return nil, err
	}
	t, err := scanTemplate(s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT %s FROM %s WHERE id = ?`, templateCols, table), id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, openapi.NotFound(templateNotFoundCode(kind), "%s template %d does not exist", kind, id)
		}
		return nil, err
	}
	t.Kind = kind
	return t, nil
}

func (s *Store) ListTemplates(ctx context.Context, kind string, tenantID int64, pageNo, pageSize int) ([]Template, int64, error) {
	table, err := templateTable(kind)
	if err != nil {
		return nil, 0, err
	}
	pageNo, pageSize = clampPage(pageNo, pageSize)
	var total int64
	if err := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(1) FROM %s WHERE tenant_id = ?`, table), tenantID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT %s FROM %s WHERE tenant_id = ? ORDER BY id LIMIT ? OFFSET ?`, templateCols, table),
		tenantID, pageSize, (pageNo-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Template
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, 0, err
		}
		t.Kind = kind
		out = append(out, *t)
	}
	return out, total, rows.Err()
}

func (s *Store) GetTemplatesByIDs(ctx context.Context, kind string, ids []int64) ([]Template, error) {
	table, err := templateTable(kind)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM %s WHERE id IN (%s) ORDER BY id`, templateCols, table, ph), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Template
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, err
		}
		t.Kind = kind
		out = append(out, *t)
	}
	return out, rows.Err()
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

// ---------------------------------------------------------------- pipelines

const pipelineCols = `id, tenant_id, name, state, notify_config, capability_class, max_concurrency, created_at, updated_at`

func scanPipeline(row interface{ Scan(...any) error }) (*Pipeline, error) {
	var p Pipeline
	var notify string
	var created, updated int64
	if err := row.Scan(&p.ID, &p.TenantID, &p.Name, &p.State, &notify, &p.CapabilityClass, &p.MaxConcurrency, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	_ = json.Unmarshal([]byte(notify), &p.NotifyConfig)
	p.CreatedAt, p.UpdatedAt = db.Time(created), db.Time(updated)
	return &p, nil
}

func (s *Store) CreatePipeline(ctx context.Context, p *Pipeline) error {
	now := db.Now()
	if p.CapabilityClass == "" {
		p.CapabilityClass = DefaultCapabilityClass
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO mps_pipelines(tenant_id, name, state, notify_config, capability_class, max_concurrency, created_at, updated_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		p.TenantID, p.Name, p.State, jsonString(p.NotifyConfig), p.CapabilityClass, p.MaxConcurrency, now, now)
	if err != nil {
		if isUnique(err) {
			return openapi.Conflict("EntityAlreadyExists.Pipeline", "pipeline %q already exists", p.Name)
		}
		return err
	}
	p.ID, _ = res.LastInsertId()
	p.CreatedAt, p.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) UpdatePipeline(ctx context.Context, p *Pipeline) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE mps_pipelines SET name = COALESCE(NULLIF(?, ''), name), state = COALESCE(NULLIF(?, ''), state),
		 notify_config = COALESCE(NULLIF(?, ''), notify_config), capability_class = COALESCE(NULLIF(?, ''), capability_class),
		 max_concurrency = ?, updated_at = ? WHERE id = ? AND tenant_id = ?`,
		p.Name, p.State, jsonString(p.NotifyConfig), p.CapabilityClass, p.MaxConcurrency, db.Now(), p.ID, p.TenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidPipelineId.NotFound", "pipeline %d does not exist", p.ID)
	}
	return nil
}

func (s *Store) DeletePipeline(ctx context.Context, id, tenantID int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mps_pipelines WHERE id = ? AND tenant_id = ?`, id, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidPipelineId.NotFound", "pipeline %d does not exist", id)
	}
	return nil
}

func (s *Store) GetPipeline(ctx context.Context, id int64) (*Pipeline, error) {
	p, err := scanPipeline(s.db.QueryRowContext(ctx, `SELECT `+pipelineCols+` FROM mps_pipelines WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, openapi.NotFound("InvalidPipelineId.NotFound", "pipeline %d does not exist", id)
		}
		return nil, err
	}
	return p, nil
}

func (s *Store) GetPipelineByName(ctx context.Context, tenantID int64, name string) (*Pipeline, error) {
	p, err := scanPipeline(s.db.QueryRowContext(ctx,
		`SELECT `+pipelineCols+` FROM mps_pipelines WHERE tenant_id = ? AND name = ?`, tenantID, name))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, openapi.NotFound("InvalidPipeline.NotFound", "pipeline %q does not exist", name)
		}
		return nil, err
	}
	return p, nil
}

func (s *Store) ListPipelines(ctx context.Context, tenantID int64, pageNo, pageSize int, name string) ([]Pipeline, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `tenant_id = ?`
	args := []any{tenantID}
	if name != "" {
		where += ` AND name LIKE ?`
		args = append(args, "%"+name+"%")
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM mps_pipelines WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+pipelineCols+` FROM mps_pipelines WHERE `+where+` ORDER BY id LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Pipeline
	for rows.Next() {
		p, err := scanPipeline(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *p)
	}
	return out, total, rows.Err()
}

// ---------------------------------------------------------------- workflows

const workflowCols = `id, tenant_id, name, topology, state, created_at, updated_at`

func scanWorkflow(row interface{ Scan(...any) error }) (*Workflow, error) {
	var w Workflow
	var topo string
	var created, updated int64
	if err := row.Scan(&w.ID, &w.TenantID, &w.Name, &topo, &w.State, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	_ = json.Unmarshal([]byte(topo), &w.Topology)
	w.CreatedAt, w.UpdatedAt = db.Time(created), db.Time(updated)
	return &w, nil
}

func (s *Store) CreateWorkflow(ctx context.Context, w *Workflow) error {
	now := db.Now()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO mps_workflows(tenant_id, name, topology, state, created_at, updated_at) VALUES(?, ?, ?, ?, ?, ?)`,
		w.TenantID, w.Name, jsonString(w.Topology), w.State, now, now)
	if err != nil {
		if isUnique(err) {
			return openapi.Conflict("EntityAlreadyExists.MediaWorkflow", "workflow %q already exists", w.Name)
		}
		return err
	}
	w.ID, _ = res.LastInsertId()
	w.CreatedAt, w.UpdatedAt = db.Time(now), db.Time(now)
	return nil
}

func (s *Store) UpdateWorkflow(ctx context.Context, w *Workflow, updateTopology bool) error {
	topo := ""
	if updateTopology {
		topo = jsonString(w.Topology)
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE mps_workflows SET name = COALESCE(NULLIF(?, ''), name), topology = COALESCE(NULLIF(?, ''), topology),
		 state = COALESCE(NULLIF(?, ''), state), updated_at = ? WHERE id = ? AND tenant_id = ?`,
		w.Name, topo, w.State, db.Now(), w.ID, w.TenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidMediaWorkflowId.NotFound", "workflow %d does not exist", w.ID)
	}
	return nil
}

func (s *Store) DeleteWorkflow(ctx context.Context, id, tenantID int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mps_workflows WHERE id = ? AND tenant_id = ?`, id, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidMediaWorkflowId.NotFound", "workflow %d does not exist", id)
	}
	return nil
}

func (s *Store) GetWorkflow(ctx context.Context, id int64) (*Workflow, error) {
	w, err := scanWorkflow(s.db.QueryRowContext(ctx, `SELECT `+workflowCols+` FROM mps_workflows WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, openapi.NotFound("InvalidMediaWorkflowId.NotFound", "workflow %d does not exist", id)
		}
		return nil, err
	}
	return w, nil
}

func (s *Store) ListWorkflows(ctx context.Context, tenantID int64, pageNo, pageSize int, name string) ([]Workflow, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `tenant_id = ?`
	args := []any{tenantID}
	if name != "" {
		where += ` AND name LIKE ?`
		args = append(args, "%"+name+"%")
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM mps_workflows WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+workflowCols+` FROM mps_workflows WHERE `+where+` ORDER BY id LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Workflow
	for rows.Next() {
		w, err := scanWorkflow(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *w)
	}
	return out, total, rows.Err()
}

// ---------------------------------------------------------------- jobs

const jobCols = `id, tenant_id, job_type, state, pipeline_id, input, outputs, output_bucket, output_location,
	snapshot_config, analysis_config, result, progress, code, message, user_data, client_request_id, priority,
	attempts, worker_id, lease_until, cancel_requested, workflow_exec_id, workflow_node_id, created_at, started_at,
	finished_at, updated_at`

type rowScanner interface{ Scan(dest ...any) error }

func scanJob(row rowScanner) (*Job, error) {
	var j Job
	var input, outputs, snapshotCfg, analysisCfg, result string
	var created, started, finished int64
	var cancel int
	err := row.Scan(&j.ID, &j.TenantID, &j.Type, &j.State, &j.PipelineID, &input, &outputs, &j.OutputBucket,
		&j.OutputLocation, &snapshotCfg, &analysisCfg, &result, &j.Progress, &j.Code, &j.Message, &j.UserData,
		&j.ClientRequestID, &j.Priority, &j.Attempts, &j.WorkerID, &j.LeaseUntil, &cancel, &j.WorkflowExecutionID,
		&j.WorkflowNodeID, &created, &started, &finished, new(int64))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	j.CancelRequested = cancel != 0
	_ = json.Unmarshal([]byte(input), &j.Input)
	_ = json.Unmarshal([]byte(outputs), &j.Outputs)
	j.RequestOutputs = j.Outputs
	if snapshotCfg != "" {
		var sc SnapshotConfig
		if json.Unmarshal([]byte(snapshotCfg), &sc) == nil {
			j.SnapshotConfig = &sc
		}
	}
	if analysisCfg != "" {
		var ac ffmpeg.AnalysisConfig
		if json.Unmarshal([]byte(analysisCfg), &ac) == nil {
			j.AnalysisConfig = &ac
		}
	}
	if result != "" {
		var r JobResult
		if json.Unmarshal([]byte(result), &r) == nil {
			if len(r.Outputs) > 0 {
				j.Outputs = r.Outputs
			}
			j.Snapshots, j.Sprite, j.MediaInfo, j.Analysis = r.Snapshots, r.Sprite, r.MediaInfo, r.Analysis
		}
	}
	j.CreatedAt = db.Time(created)
	if started > 0 {
		t := db.Time(started)
		j.StartedAt = &t
	}
	if finished > 0 {
		t := db.Time(finished)
		j.FinishedAt = &t
	}
	if len(j.Outputs) > 0 {
		first := j.Outputs[0]
		j.Output = &first
	}
	return &j, nil
}

// CreateJob inserts a job. When the job carries a ClientRequestID that was
// already used by the same tenant, the existing job is returned instead
// (created=false).
func (s *Store) CreateJob(ctx context.Context, j *Job) (created bool, existing *Job, err error) {
	now := db.Now()
	err = db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		if j.ClientRequestID != "" {
			var jobID string
			e := tx.QueryRowContext(ctx, `SELECT job_id FROM mps_idempotency WHERE tenant_id = ? AND client_request_id = ?`,
				j.TenantID, j.ClientRequestID).Scan(&jobID)
			if e == nil {
				row := tx.QueryRowContext(ctx, `SELECT `+jobCols+` FROM mps_jobs WHERE id = ?`, jobID)
				ex, e2 := scanJob(row)
				if e2 != nil {
					return e2
				}
				existing = ex
				return nil
			}
			if !errors.Is(e, sql.ErrNoRows) {
				return e
			}
		}
		snapshotJSON, analysisJSON := "", ""
		if j.SnapshotConfig != nil {
			snapshotJSON = jsonString(j.SnapshotConfig)
		}
		if j.AnalysisConfig != nil {
			analysisJSON = jsonString(j.AnalysisConfig)
		}
		// The capability class is fixed at submission: it decides which
		// queue the dispatcher puts the job id into.
		class := DefaultCapabilityClass
		if j.PipelineID != 0 {
			var c string
			if e := tx.QueryRowContext(ctx, `SELECT capability_class FROM mps_pipelines WHERE id = ?`, j.PipelineID).Scan(&c); e == nil && c != "" {
				class = c
			}
		}
		// ffmpeg_log is written explicitly: on MySQL a TEXT column cannot
		// carry a default, so every NOT NULL column must be in the INSERT.
		_, e := tx.ExecContext(ctx, `INSERT INTO mps_jobs(`+jobCols+`, capability_class, enqueued_at, ffmpeg_log) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			j.ID, j.TenantID, j.Type, j.State, j.PipelineID, jsonString(j.Input), jsonString(j.Outputs), j.OutputBucket,
			j.OutputLocation, snapshotJSON, analysisJSON, "", 0, "", "", j.UserData,
			j.ClientRequestID, j.Priority, 0, "", 0, 0, j.WorkflowExecutionID, j.WorkflowNodeID, now, 0, 0, now,
			class, 0, "")
		if e != nil {
			return e
		}
		if j.ClientRequestID != "" {
			if _, e := tx.ExecContext(ctx, `INSERT INTO mps_idempotency(tenant_id, client_request_id, job_id, created_at) VALUES(?, ?, ?, ?)`,
				j.TenantID, j.ClientRequestID, j.ID, now); e != nil {
				return e
			}
		}
		j.CreatedAt = db.Time(now)
		return nil
	})
	if err != nil && isUnique(err) && j.ClientRequestID != "" {
		// A concurrent request with the same ClientRequestId won the race:
		// return its job instead of failing (G-42).
		if ex, e2 := s.JobByClientRequestID(ctx, j.TenantID, j.ClientRequestID); e2 == nil {
			return false, ex, nil
		}
	}
	if err != nil {
		return false, nil, err
	}
	return existing == nil, existing, nil
}

// JobByClientRequestID returns the job a tenant created under an
// idempotency key.
func (s *Store) JobByClientRequestID(ctx context.Context, tenantID int64, clientRequestID string) (*Job, error) {
	var jobID string
	err := s.db.QueryRowContext(ctx, `SELECT job_id FROM mps_idempotency WHERE tenant_id = ? AND client_request_id = ?`,
		tenantID, clientRequestID).Scan(&jobID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, openapi.NotFound("InvalidJobId.NotFound", "no job for client request id %q", clientRequestID)
		}
		return nil, err
	}
	return s.GetJob(ctx, jobID)
}

func (s *Store) GetJob(ctx context.Context, id string) (*Job, error) {
	j, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobCols+` FROM mps_jobs WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, openapi.NotFound("InvalidJobId.NotFound", "job %q does not exist", id)
		}
		return nil, err
	}
	return j, nil
}

func (s *Store) ListJobsByIDs(ctx context.Context, ids []string) ([]*Job, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+jobCols+` FROM mps_jobs WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// RequestCancel flags a job for cancellation. Submitted jobs are canceled
// immediately; running jobs are canceled by their worker.
func (s *Store) RequestCancel(ctx context.Context, id string, tenantID int64) (*Job, error) {
	now := db.Now()
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `SELECT `+jobCols+` FROM mps_jobs WHERE id = ? AND tenant_id = ?`, id, tenantID)
		j, err := scanJob(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return openapi.NotFound("InvalidJobId.NotFound", "job %q does not exist", id)
			}
			return err
		}
		switch j.State {
		case StateSubmitted:
			// A waiting job is canceled at once; it still gets its
			// completion callback (DESIGN-PLATFORM.md 9.1).
			_, err = tx.ExecContext(ctx, `UPDATE mps_jobs SET state = ?, cancel_requested = 1, finished_at = ?, notify_pending = 1, updated_at = ? WHERE id = ?`,
				StateCanceled, now, now, id)
		case StateTranscoding:
			_, err = tx.ExecContext(ctx, `UPDATE mps_jobs SET cancel_requested = 1, updated_at = ? WHERE id = ?`, now, id)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetJob(ctx, id)
}

// ClaimJob assigns the next runnable job of the worker's capability class to
// a worker (database polling mode: dispatch.mode=db, and the degraded mode
// of queue dispatch). It is correct without locking reads: two workers that
// pick the same row race on the conditional update and only one wins.
func (s *Store) ClaimJob(ctx context.Context, workerID, class string, lease time.Duration) (*Job, error) {
	now := db.Now()
	if class == "" {
		class = DefaultCapabilityClass
	}
	var claimed *Job
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `SELECT `+jobCols+` FROM mps_jobs j
			WHERE j.state = ? AND j.cancel_requested = 0 AND j.capability_class = ?
			  AND NOT EXISTS (SELECT 1 FROM mps_pipelines p WHERE p.id = j.pipeline_id AND p.state = ?)
			ORDER BY j.priority DESC, j.created_at ASC LIMIT 1`, StateSubmitted, class, PipelinePaused)
		j, err := scanJob(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE mps_jobs SET state = ?, worker_id = ?, lease_until = ?, started_at = ?,
			attempts = attempts + 1, updated_at = ? WHERE id = ? AND state = ?`,
			StateTranscoding, workerID, now+lease.Milliseconds(), now, now, j.ID, StateSubmitted)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		j.State, j.WorkerID, j.Attempts = StateTranscoding, workerID, j.Attempts+1
		t := db.Time(now)
		j.StartedAt = &t
		claimed = j
		return nil
	})
	return claimed, err
}

// Heartbeat renews a lease. lost is true when the job is no longer owned by
// this worker; cancel is true when the job was flagged for cancellation.
func (s *Store) Heartbeat(ctx context.Context, id, workerID string, lease time.Duration) (cancel, lost bool, err error) {
	now := db.Now()
	res, err := s.db.ExecContext(ctx, `UPDATE mps_jobs SET lease_until = ?, updated_at = ? WHERE id = ? AND worker_id = ? AND state = ?`,
		now+lease.Milliseconds(), now, id, workerID, StateTranscoding)
	if err != nil {
		return false, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, true, nil
	}
	var c int
	if err := s.db.QueryRowContext(ctx, `SELECT cancel_requested FROM mps_jobs WHERE id = ?`, id).Scan(&c); err != nil {
		return false, false, err
	}
	return c != 0, false, nil
}

func (s *Store) UpdateProgress(ctx context.Context, id string, progress int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mps_jobs SET progress = ?, updated_at = ? WHERE id = ? AND state = ?`,
		progress, db.Now(), id, StateTranscoding)
	return err
}

// FinishJob records a terminal state, result and error, and flags the job
// for notification.
func (s *Store) FinishJob(ctx context.Context, id, state string, result *JobResult, code, message string) error {
	now := db.Now()
	res := ""
	if result != nil {
		res = jsonString(result)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE mps_jobs SET state = ?, result = COALESCE(NULLIF(?, ''), result), code = ?, message = ?,
		progress = CASE WHEN ? = ? THEN 100 ELSE progress END, worker_id = '', lease_until = 0, finished_at = ?, notify_pending = 1, updated_at = ?
		WHERE id = ?`,
		state, res, code, message, state, StateSuccess, now, now, id)
	return err
}

// SaveFFmpegLog stores the tail of ffmpeg's output of the latest attempt.
func (s *Store) SaveFFmpegLog(ctx context.Context, id, log string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mps_jobs SET ffmpeg_log = ? WHERE id = ?`, log, id)
	return err
}

// JobFFmpegLog returns the stored ffmpeg log tail of a job.
func (s *Store) JobFFmpegLog(ctx context.Context, id string) (string, error) {
	var log string
	err := s.db.QueryRowContext(ctx, `SELECT ffmpeg_log FROM mps_jobs WHERE id = ?`, id).Scan(&log)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", openapi.NotFound("InvalidJobId.NotFound", "job %q does not exist", id)
		}
		return "", err
	}
	return log, nil
}

// JobStateCounts returns how many jobs are in each state.
func (s *Store) JobStateCounts(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT state, COUNT(1) FROM mps_jobs GROUP BY state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var state string
		var n int64
		if err := rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		out[state] = n
	}
	return out, rows.Err()
}

// SavePartialResult stores the outputs finished so far of a running job,
// so that a job that fails later still shows what it completed
// (DESIGN-PLATFORM.md 9.1).
func (s *Store) SavePartialResult(ctx context.Context, id string, result *JobResult) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mps_jobs SET result = ?, updated_at = ? WHERE id = ? AND state = ?`,
		jsonString(result), db.Now(), id, StateTranscoding)
	return err
}

// RequeueJob returns a running job to the queue for another attempt. Its
// enqueue record is cleared, so the dispatcher treats it as a new job.
func (s *Store) RequeueJob(ctx context.Context, id, message string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mps_jobs SET state = ?, worker_id = '', lease_until = 0, enqueued_at = 0, message = ?, updated_at = ? WHERE id = ?`,
		StateSubmitted, message, db.Now(), id)
	return err
}

// ReapExpiredLeases recovers jobs whose worker died and cancels jobs whose
// worker vanished after a cancel request.
func (s *Store) ReapExpiredLeases(ctx context.Context, maxAttempts int) (requeued, failed, canceled int64, err error) {
	now := db.Now()
	exec := func(q string, args ...any) (int64, error) {
		res, e := s.db.ExecContext(ctx, q, args...)
		if e != nil {
			return 0, e
		}
		n, _ := res.RowsAffected()
		return n, nil
	}
	if requeued, err = exec(`UPDATE mps_jobs SET state = ?, worker_id = '', lease_until = 0, enqueued_at = 0,
		message = 'worker lease expired, job requeued', updated_at = ?
		WHERE state = ? AND lease_until < ? AND cancel_requested = 0 AND attempts < ?`,
		StateSubmitted, now, StateTranscoding, now, maxAttempts); err != nil {
		return
	}
	if failed, err = exec(`UPDATE mps_jobs SET state = ?, code = 'WorkerLost', message = 'worker lease expired and retry limit reached',
		worker_id = '', lease_until = 0, finished_at = ?, notify_pending = 1, updated_at = ?
		WHERE state = ? AND lease_until < ? AND cancel_requested = 0 AND attempts >= ?`,
		StateFail, now, now, StateTranscoding, now, maxAttempts); err != nil {
		return
	}
	if canceled, err = exec(`UPDATE mps_jobs SET state = ?, worker_id = '', lease_until = 0, finished_at = ?, notify_pending = 1, updated_at = ?
		WHERE cancel_requested = 1 AND ((state = ?) OR (state = ? AND lease_until < ?))`,
		StateCanceled, now, now, StateSubmitted, StateTranscoding, now); err != nil {
		return
	}
	return
}

// JobsPendingNotification returns terminal jobs that still need a callback.
func (s *Store) JobsPendingNotification(ctx context.Context, limit int) ([]*Job, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+jobCols+` FROM mps_jobs WHERE notify_pending = 1 ORDER BY updated_at LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) ClearNotifyPending(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mps_jobs SET notify_pending = 0 WHERE id = ?`, id)
	return err
}

// ListJobs returns a page of jobs for a tenant (newest first), optionally
// filtered by state and type.
func (s *Store) ListJobs(ctx context.Context, tenantID int64, state, jobType string, pageNo, pageSize int) ([]*Job, int64, error) {
	return s.listJobs(ctx, &tenantID, ListJobsRequest{State: state, JobType: jobType}, pageNo, pageSize)
}

// A nil owner is used only by the root-only ListAllJobs action.
func (s *Store) listJobs(ctx context.Context, owner *int64, f ListJobsRequest, pageNo, pageSize int) ([]*Job, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := "1 = 1"
	var args []any
	if owner != nil {
		where += " AND tenant_id = ?"
		args = append(args, *owner)
	}
	if f.State != "" {
		where += " AND state = ?"
		args = append(args, f.State)
	}
	if f.JobType != "" {
		where += " AND job_type = ?"
		args = append(args, f.JobType)
	}
	if f.PipelineID != 0 {
		where += " AND pipeline_id = ?"
		args = append(args, f.PipelineID.Int64())
	}
	if f.StartTime != "" {
		t, err := time.Parse(time.RFC3339, f.StartTime)
		if err != nil {
			return nil, 0, openapi.InvalidParameter("StartTime must be an RFC3339 timestamp")
		}
		where += " AND created_at >= ?"
		args = append(args, t.UnixMilli())
	}
	if f.EndTime != "" {
		t, err := time.Parse(time.RFC3339, f.EndTime)
		if err != nil {
			return nil, 0, openapi.InvalidParameter("EndTime must be an RFC3339 timestamp")
		}
		where += " AND created_at <= ?"
		args = append(args, t.UnixMilli())
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM mps_jobs WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+jobCols+` FROM mps_jobs WHERE `+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, j)
	}
	return out, total, rows.Err()
}

// ---------------------------------------------------------------- workflow executions

const execCols = `id, tenant_id, workflow_id, state, input, user_data, client_request_id, activities, worker_id, lease_until,
	created_at, finished_at, updated_at`

func scanExecution(row rowScanner) (*WorkflowExecution, error) {
	var e WorkflowExecution
	var input, activities string
	var created, finished int64
	err := row.Scan(&e.ID, &e.TenantID, &e.WorkflowID, &e.State, &input, &e.UserData, &e.ClientRequestID, &activities,
		&e.WorkerID, &e.LeaseUntil, &created, &finished, new(int64))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	_ = json.Unmarshal([]byte(input), &e.Input)
	if json.Unmarshal([]byte(activities), &e.Activities) != nil || e.Activities == nil {
		e.Activities = map[string]ActivityState{}
	}
	e.CreatedAt = db.Time(created)
	if finished > 0 {
		t := db.Time(finished)
		e.FinishedAt = &t
	}
	return &e, nil
}

func (s *Store) CreateExecution(ctx context.Context, e *WorkflowExecution) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO mps_workflow_executions(`+execCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, '', 0, ?, 0, ?)`,
		e.ID, e.TenantID, e.WorkflowID, e.State, jsonString(e.Input), e.UserData, e.ClientRequestID,
		jsonString(e.Activities), now, now)
	if err != nil {
		return err
	}
	e.CreatedAt = db.Time(now)
	return nil
}

func (s *Store) GetExecution(ctx context.Context, id string) (*WorkflowExecution, error) {
	e, err := scanExecution(s.db.QueryRowContext(ctx, `SELECT `+execCols+` FROM mps_workflow_executions WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, openapi.NotFound("InvalidRunId.NotFound", "workflow execution %q does not exist", id)
		}
		return nil, err
	}
	return e, nil
}

func (s *Store) ListExecutions(ctx context.Context, tenantID, workflowID int64, pageNo, pageSize int) ([]*WorkflowExecution, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `tenant_id = ?`
	args := []any{tenantID}
	if workflowID > 0 {
		where += ` AND workflow_id = ?`
		args = append(args, workflowID)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM mps_workflow_executions WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+execCols+` FROM mps_workflow_executions WHERE `+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*WorkflowExecution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// ClaimExecution leases one running execution for advancement.
func (s *Store) ClaimExecution(ctx context.Context, workerID string, lease time.Duration) (*WorkflowExecution, error) {
	now := db.Now()
	var claimed *WorkflowExecution
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `SELECT `+execCols+` FROM mps_workflow_executions WHERE state = ? AND lease_until < ? ORDER BY created_at LIMIT 1`,
			StateTranscoding, now)
		e, err := scanExecution(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE mps_workflow_executions SET worker_id = ?, lease_until = ?, updated_at = ? WHERE id = ? AND lease_until < ?`,
			workerID, now+lease.Milliseconds(), now, e.ID, now)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		e.WorkerID = workerID
		claimed = e
		return nil
	})
	return claimed, err
}

// SaveExecution persists the activity states and, when terminal, the final
// state. The lease is released so the execution can be picked up again.
func (s *Store) SaveExecution(ctx context.Context, e *WorkflowExecution, release bool) error {
	now := db.Now()
	lease := e.LeaseUntil
	if release {
		lease = 0
	}
	finished := int64(0)
	if e.FinishedAt != nil {
		finished = e.FinishedAt.UnixMilli()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE mps_workflow_executions SET state = ?, activities = ?, worker_id = '', lease_until = ?,
		finished_at = ?, updated_at = ? WHERE id = ?`,
		e.State, jsonString(e.Activities), lease, finished, now, e.ID)
	return err
}

// ---------------------------------------------------------------- notifications

func (s *Store) EnqueueNotification(ctx context.Context, n *Notification) error {
	now := db.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO mps_notifications(job_id, event_type, url, payload, status, attempts, next_retry_at, last_error, created_at, updated_at)
		VALUES(?, ?, ?, ?, 'Pending', 0, ?, '', ?, ?)`,
		n.JobID, n.EventType, n.URL, n.Payload, now, now, now)
	return err
}

func (s *Store) DueNotifications(ctx context.Context, limit int) ([]Notification, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, job_id, event_type, url, payload, status, attempts, next_retry_at, last_error, created_at
		FROM mps_notifications WHERE status = 'Pending' AND next_retry_at <= ? ORDER BY id LIMIT ?`, db.Now(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Notification
	for rows.Next() {
		var n Notification
		var created int64
		if err := rows.Scan(&n.ID, &n.JobID, &n.EventType, &n.URL, &n.Payload, &n.Status, &n.Attempts, &n.NextRetryAt, &n.LastError, &created); err != nil {
			return nil, err
		}
		n.CreatedAt = db.Time(created)
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) MarkNotification(ctx context.Context, id int64, status string, attempts int, nextRetry int64, lastErr string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mps_notifications SET status = ?, attempts = ?, next_retry_at = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		status, attempts, nextRetry, lastErr, db.Now(), id)
	return err
}

// NotifyJob queues a callback for a finished job and clears its pending
// flag atomically, so a crash can never drop or duplicate the event.
func (s *Store) NotifyJob(ctx context.Context, n *Notification) error {
	now := db.Now()
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mps_notifications(job_id, event_type, url, payload, status, attempts, next_retry_at, last_error, created_at, updated_at)
			VALUES(?, ?, ?, ?, 'Pending', 0, ?, '', ?, ?)`, n.JobID, n.EventType, n.URL, n.Payload, now, now, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE mps_jobs SET notify_pending = 0 WHERE id = ?`, n.JobID)
		return err
	})
}

// SetJobWorkflow tags a job with its workflow execution and activity.
func (s *Store) SetJobWorkflow(ctx context.Context, id, execID, nodeID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mps_jobs SET workflow_exec_id = ?, workflow_node_id = ?, updated_at = ? WHERE id = ?`,
		execID, nodeID, db.Now(), id)
	return err
}

// FindExecutionByClientRequestID returns a previous run submitted with the
// same client request id.
func (s *Store) FindExecutionByClientRequestID(ctx context.Context, tenantID int64, clientRequestID string) (*WorkflowExecution, error) {
	if clientRequestID == "" {
		return nil, nil
	}
	e, err := scanExecution(s.db.QueryRowContext(ctx,
		`SELECT `+execCols+` FROM mps_workflow_executions WHERE tenant_id = ? AND client_request_id = ?`, tenantID, clientRequestID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return e, nil
}

// CountNotifications returns the number of notifications in a status.
// ListNotifications returns a page of a tenant's notification records,
// newest first.
func (s *Store) ListNotifications(ctx context.Context, tenantID int64, jobID, status string, pageNo, pageSize int) ([]Notification, int64, error) {
	pageNo, pageSize = clampPage(pageNo, pageSize)
	where := `j.tenant_id = ?`
	args := []any{tenantID}
	if jobID != "" {
		where += ` AND n.job_id = ?`
		args = append(args, jobID)
	}
	if status != "" {
		where += ` AND n.status = ?`
		args = append(args, status)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM mps_notifications n JOIN mps_jobs j ON j.id = n.job_id WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (pageNo-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT n.id, n.job_id, n.event_type, n.url, n.payload, n.status, n.attempts,
		n.next_retry_at, n.last_error, n.created_at, n.updated_at
		FROM mps_notifications n JOIN mps_jobs j ON j.id = n.job_id WHERE `+where+` ORDER BY n.id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Notification
	for rows.Next() {
		var n Notification
		var created, updated int64
		if err := rows.Scan(&n.ID, &n.JobID, &n.EventType, &n.URL, &n.Payload, &n.Status, &n.Attempts,
			&n.NextRetryAt, &n.LastError, &created, &updated); err != nil {
			return nil, 0, err
		}
		n.CreatedAt, n.UpdatedAt = db.Time(created), db.Time(updated)
		out = append(out, n)
	}
	return out, total, rows.Err()
}

// GetNotification returns one notification record of a tenant.
func (s *Store) GetNotification(ctx context.Context, tenantID, id int64) (*Notification, error) {
	var n Notification
	var created, updated int64
	err := s.db.QueryRowContext(ctx, `SELECT n.id, n.job_id, n.event_type, n.url, n.payload, n.status, n.attempts,
		n.next_retry_at, n.last_error, n.created_at, n.updated_at
		FROM mps_notifications n JOIN mps_jobs j ON j.id = n.job_id WHERE n.id = ? AND j.tenant_id = ?`, id, tenantID).
		Scan(&n.ID, &n.JobID, &n.EventType, &n.URL, &n.Payload, &n.Status, &n.Attempts,
			&n.NextRetryAt, &n.LastError, &created, &updated)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, openapi.NotFound("InvalidNotificationId.NotFound", "notification %d does not exist", id)
		}
		return nil, err
	}
	n.CreatedAt, n.UpdatedAt = db.Time(created), db.Time(updated)
	return &n, nil
}

// ResetNotification queues a notification for another delivery.
func (s *Store) ResetNotification(ctx context.Context, id int64) error {
	now := db.Now()
	res, err := s.db.ExecContext(ctx, `UPDATE mps_notifications SET status = 'Pending', attempts = 0, next_retry_at = ?, last_error = '', updated_at = ? WHERE id = ?`,
		now, now, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidNotificationId.NotFound", "notification %d does not exist", id)
	}
	return nil
}

func (s *Store) CountNotifications(ctx context.Context, status string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM mps_notifications WHERE status = ?`, status).Scan(&n)
	return n, err
}

// jobStatistics groups submissions by local calendar day and current state
// in one query. Use Go for the day boundaries so DST works on both databases.
func (s *Store) jobStatistics(ctx context.Context, owner int64, now time.Time) (*GetJobStatisticsResponse, error) {
	out := &GetJobStatisticsResponse{States: make(map[string]int64), Daily: make([]DailyJobCount, 7)}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	query := "SELECT state, CASE"
	var args []any
	for i := 6; i >= 0; i-- {
		start := today.AddDate(0, 0, i-6)
		out.Daily[i].Date = start.Format(time.DateOnly)
		query += " WHEN created_at >= ? THEN " + strconv.Itoa(i)
		args = append(args, start.UnixMilli())
	}
	query += " ELSE -1 END AS day_index, COUNT(1) FROM mps_jobs WHERE tenant_id = ? GROUP BY state, day_index"
	rows, err := s.db.QueryContext(ctx, query, append(args, owner)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var day int
		var count int64
		if err := rows.Scan(&state, &day, &count); err != nil {
			return nil, err
		}
		out.States[state] += count
		if day >= 0 {
			out.Daily[day].Total += count
		}
	}
	return out, rows.Err()
}
