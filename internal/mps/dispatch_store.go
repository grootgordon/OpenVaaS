package mps

import (
	"context"
	"database/sql"
	"errors"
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

// The dispatcher selects the job ids it may enqueue for one capability
// class with two queries that never overlap:
//
//   - new jobs: waiting and never enqueued (enqueued_at = 0);
//   - stale jobs: waiting, enqueued before a cut-off — their id may have
//     been lost from the queue (Redis flushed, a worker died after popping).
//
// A job is therefore enqueued once, not once per round; re-enqueueing is
// the reconciliation's job. Ordering is the first two levels of the
// dispatcher's policy (priority, then submission time); pipeline
// concurrency quota and tenant fairness are layered on in M2
// (DESIGN-PLATFORM.md 7.4).
const (
	newJobsSQL = `SELECT j.id FROM mps_jobs j
		WHERE j.state = ? AND j.cancel_requested = 0 AND j.capability_class = ? AND j.enqueued_at = 0
		  AND NOT EXISTS (SELECT 1 FROM mps_pipelines p WHERE p.id = j.pipeline_id AND p.state = ?)
		ORDER BY j.priority DESC, j.created_at ASC LIMIT ?`
	staleJobsSQL = `SELECT j.id FROM mps_jobs j
		WHERE j.state = ? AND j.cancel_requested = 0 AND j.capability_class = ? AND j.enqueued_at > 0 AND j.enqueued_at < ?
		  AND NOT EXISTS (SELECT 1 FROM mps_pipelines p WHERE p.id = j.pipeline_id AND p.state = ?)
		ORDER BY j.priority DESC, j.created_at ASC LIMIT ?`
)

// NewJobIDs returns up to limit job ids that are waiting for a worker of
// the given capability class and have not been enqueued yet.
func (s *Store) NewJobIDs(ctx context.Context, class string, limit int) ([]string, error) {
	return s.jobIDs(ctx, newJobsSQL, StateSubmitted, class, PipelinePaused, limit)
}

// StaleJobIDs returns up to limit job ids that are still waiting and were
// last enqueued before the cut-off (unix ms).
func (s *Store) StaleJobIDs(ctx context.Context, class string, before int64, limit int) ([]string, error) {
	return s.jobIDs(ctx, staleJobsSQL, StateSubmitted, class, before, PipelinePaused, limit)
}

func (s *Store) jobIDs(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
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
