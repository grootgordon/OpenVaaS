package mps

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
)

// DefaultCapabilityClass is the class of ordinary CPU workers.
const DefaultCapabilityClass = "default"

// Worker statuses in the registry.
const (
	WorkerNormal   = "Normal"
	WorkerDraining = "Draining"
	WorkerDrained  = "Drained"
)

var capabilityClassPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidCapabilityClass reports whether s is usable as a capability class. The
// class becomes part of a Redis key and is matched in SQL, so the character
// set is deliberately narrow.
func ValidCapabilityClass(s string) bool { return capabilityClassPattern.MatchString(s) }

// WorkerRegistration is a worker's row in the registry. Workers write it
// every few seconds (DESIGN-PLATFORM.md 7.6): the dispatcher sizes each
// capability class's queue from the healthy workers, and operators see which
// workers are online and how loaded they are.
type WorkerRegistration struct {
	ID              string
	CapabilityClass string
	GPUSpec         string
	Encoders        string // JSON list of hardware encoders found at start-up
	Concurrency     int
	Running         int
	Status          string
	Version         string
	StartedAt       int64
	HeartbeatAt     int64
}

const workerCols = `worker_id, capability_class, gpu_spec, encoders, concurrency, running, status, version, started_at, heartbeat_at`

// HeartbeatWorker writes the worker's registration row (insert or update).
func (s *Store) HeartbeatWorker(ctx context.Context, w WorkerRegistration) error {
	if w.CapabilityClass == "" {
		w.CapabilityClass = DefaultCapabilityClass
	}
	if w.Status == "" {
		w.Status = WorkerNormal
	}
	if w.StartedAt == 0 {
		w.StartedAt = db.Now()
	}
	update := func() (int64, error) {
		res, err := s.db.ExecContext(ctx, `UPDATE mps_workers SET capability_class = ?, gpu_spec = ?, encoders = ?,
			concurrency = ?, running = ?, status = ?, version = ?, heartbeat_at = ? WHERE worker_id = ?`,
			w.CapabilityClass, w.GPUSpec, w.Encoders, w.Concurrency, w.Running, w.Status, w.Version, db.Now(), w.ID)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		return n, nil
	}
	n, err := update()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO mps_workers(`+workerCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.CapabilityClass, w.GPUSpec, w.Encoders, w.Concurrency, w.Running, w.Status, w.Version, w.StartedAt, db.Now())
	if err != nil && isUnique(err) {
		// Another process registered the same worker id first.
		_, err = update()
	}
	return err
}

// OnlineWorkers returns the workers whose last heartbeat is at or after
// since (unix ms). A worker that stopped writing is offline after the
// caller's staleness window.
func (s *Store) OnlineWorkers(ctx context.Context, since int64) ([]WorkerRegistration, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+workerCols+` FROM mps_workers WHERE heartbeat_at >= ? ORDER BY worker_id`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkerRegistration
	for rows.Next() {
		var w WorkerRegistration
		if err := rows.Scan(&w.ID, &w.CapabilityClass, &w.GPUSpec, &w.Encoders, &w.Concurrency, &w.Running,
			&w.Status, &w.Version, &w.StartedAt, &w.HeartbeatAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// DeleteWorkersBefore removes registry rows that stopped reporting long ago.
func (s *Store) DeleteWorkersBefore(ctx context.Context, before int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mps_workers WHERE heartbeat_at < ?`, before)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// The dispatcher picks the jobs it may enqueue for one capability class
// with two queries that never overlap:
//
//   - new jobs: waiting and never enqueued (enqueued_at = 0);
//   - stale jobs: waiting, enqueued before a cut-off — their id may have
//     been lost from the queue (Redis flushed, a worker died after popping).
//
// A job is therefore enqueued once, not once per round; re-enqueueing is
// the reconciliation's job.
//
// Order (DESIGN-PLATFORM.md 7.4/9.1): the tenant with the fewest jobs in
// flight goes first, so one tenant's backlog cannot starve another; within
// a tenant, by priority and then by age. The pipeline's concurrency quota
// is applied by the dispatcher on top (PipelineInFlight, PipelineQuotas).
const (
	candidateSelect = `SELECT j.id, j.pipeline_id, j.created_at, COALESCE(l.in_flight, 0) AS in_flight
		FROM mps_jobs j
		LEFT JOIN (SELECT tenant_id, COUNT(1) AS in_flight FROM mps_jobs WHERE state IN (?, ?) GROUP BY tenant_id) l
			ON l.tenant_id = j.tenant_id
		WHERE j.state = ? AND j.cancel_requested = 0 AND j.capability_class = ? AND %s
		  AND NOT EXISTS (SELECT 1 FROM mps_pipelines p WHERE p.id = j.pipeline_id AND p.state = ?)`
	candidateOrder = ` ORDER BY in_flight ASC, j.priority DESC, j.created_at ASC LIMIT ?`
)

// Candidate is a waiting job the dispatcher may enqueue.
type Candidate struct {
	ID         string
	PipelineID int64
	CreatedAt  int64
}

// NewJobCandidates returns waiting jobs of the class that have not been
// enqueued yet, in dispatch order.
func (s *Store) NewJobCandidates(ctx context.Context, class string, limit int) ([]Candidate, error) {
	query := fmt.Sprintf(candidateSelect, "j.enqueued_at = 0") + candidateOrder
	return s.candidates(ctx, query, StateSubmitted, StateTranscoding, StateSubmitted, class, PipelinePaused, limit)
}

// StaleJobCandidates returns waiting jobs of the class that were last
// enqueued before the cut-off (unix ms), in dispatch order.
func (s *Store) StaleJobCandidates(ctx context.Context, class string, before int64, limit int) ([]Candidate, error) {
	query := fmt.Sprintf(candidateSelect, "j.enqueued_at > 0 AND j.enqueued_at < ?") + candidateOrder
	return s.candidates(ctx, query, StateSubmitted, StateTranscoding, StateSubmitted, class, before, PipelinePaused, limit)
}

func (s *Store) candidates(ctx context.Context, query string, args ...any) ([]Candidate, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Candidate
	for rows.Next() {
		var c Candidate
		var inFlight int
		if err := rows.Scan(&c.ID, &c.PipelineID, &c.CreatedAt, &inFlight); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// PipelineRunning counts the jobs of each pipeline that are running.
func (s *Store) PipelineRunning(ctx context.Context) (map[int64]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT pipeline_id, COUNT(1) FROM mps_jobs WHERE state = ? GROUP BY pipeline_id`, StateTranscoding)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// PipelinesOfJobs returns the pipeline of each of the given jobs.
func (s *Store) PipelinesOfJobs(ctx context.Context, ids []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(ids) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, pipeline_id FROM mps_jobs WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var pipeline int64
		if err := rows.Scan(&id, &pipeline); err != nil {
			return nil, err
		}
		out[id] = pipeline
	}
	return out, rows.Err()
}

// PipelineQuotas returns the concurrency quota of every pipeline (0 means
// no limit).
func (s *Store) PipelineQuotas(ctx context.Context) (map[int64]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, max_concurrency FROM mps_pipelines`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var quota int
		if err := rows.Scan(&id, &quota); err != nil {
			return nil, err
		}
		out[id] = quota
	}
	return out, rows.Err()
}

// MarkEnqueued records that the dispatcher put these job ids into a queue.
func (s *Store) MarkEnqueued(ctx context.Context, ids []string, at int64) error {
	if len(ids) == 0 {
		return nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+1)
	args = append(args, at)
	for _, id := range ids {
		args = append(args, id)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE mps_jobs SET enqueued_at = ? WHERE id IN (`+ph+`)`, args...)
	return err
}

// ClaimJobByID claims one specific job for a worker: a conditional update on
// the primary key, no locking read (DESIGN-PLATFORM.md 7.4). It returns nil
// when the job cannot be claimed — already taken by another worker, already
// canceled, or its pipeline was paused — all expected outcomes for an id
// that waited in a queue; the worker simply drops the id.
func (s *Store) ClaimJobByID(ctx context.Context, id, workerID string, lease time.Duration) (*Job, error) {
	now := db.Now()
	res, err := s.db.ExecContext(ctx, `UPDATE mps_jobs SET state = ?, worker_id = ?, lease_until = ?, started_at = ?,
		attempts = attempts + 1, updated_at = ?
		WHERE id = ? AND state = ? AND cancel_requested = 0
		  AND NOT EXISTS (SELECT 1 FROM mps_pipelines p WHERE p.id = mps_jobs.pipeline_id AND p.state = ?)`,
		StateTranscoding, workerID, now+lease.Milliseconds(), now, now, id, StateSubmitted, PipelinePaused)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, nil
	}
	j, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobCols+` FROM mps_jobs WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	// The row already reflects the claim, attempts included.
	j.State, j.WorkerID = StateTranscoding, workerID
	t := db.Time(now)
	j.StartedAt = &t
	return j, nil
}
