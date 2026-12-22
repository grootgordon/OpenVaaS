package vod

import (
	"context"
	"database/sql"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

type uploadEffects struct {
	event   string
	payload string
	groupID int64
}

// prepareUpload reads the mutable metadata once. The actual event, processing
// requests and asset state are committed together in finishUpload/finishPull.
func (s *Service) prepareUpload(ctx context.Context, session *UploadSession, size int64) (uploadEffects, error) {
	var out uploadEffects
	var body map[string]any
	switch session.Kind {
	case KindVideo:
		v, err := s.store.GetVideo(ctx, session.TenantID, session.ID)
		if err != nil {
			return out, err
		}
		return s.videoEffects(ctx, v, size)
	case KindImage:
		im, err := s.store.GetImage(ctx, session.TenantID, session.ID)
		if err != nil {
			return out, err
		}
		out.event = EventImageUploadComplete
		body = map[string]any{"ImageId": im.ImageID, "Title": im.Title, "Size": size, "Format": im.Format}
	case KindAttached:
		f, err := s.store.GetAttachedFile(ctx, session.TenantID, session.ID)
		if err != nil {
			return out, err
		}
		out.event = EventFileUploadComplete
		body = map[string]any{"FileId": f.FileID, "VideoId": f.VideoID, "FileName": f.FileName, "Size": size}
	}
	payload, err := s.callbackPayload(ctx, session.TenantID, out.event, body)
	out.payload = payload
	return out, err
}

func (s *Service) videoEffects(ctx context.Context, v *Video, size int64) (uploadEffects, error) {
	payload, err := s.callbackPayload(ctx, v.TenantID, EventUploadComplete, map[string]any{
		"VideoId": v.VideoID, "Title": v.Title, "Size": size, "Status": StatusNormal,
	})
	return uploadEffects{event: EventUploadComplete, payload: payload, groupID: v.TemplateGroupID}, err
}

func (e uploadEffects) commit(ctx context.Context, tx *sql.Tx, tenantID int64, id string) error {
	if err := enqueue(ctx, tx, tenantID, e.event, e.payload); err != nil {
		return err
	}
	if e.event != EventUploadComplete {
		return nil
	}
	now := db.Now()
	add := func(kind string, groupID int64) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO vod_ingest_jobs(request_id,tenant_id,video_id,kind,template_group_id,next_attempt_at,updated_at) VALUES(?,?,?,?,?,?,?)`, idgen.Hex(16), tenantID, id, kind, groupID, now, now)
		return err
	}
	if err := add("mediainfo", 0); err != nil {
		return err
	}
	if e.groupID != 0 {
		return add("transcode", e.groupID)
	}
	return nil
}

type ingestRequest struct {
	id, videoID, kind string
	tenantID, groupID int64
	attempts          int
}

// Flush only this video on the upload fast path. The background worker
// recovers outstanding requests even if the uploading process never returns.
func (s *Service) dispatchIngest(ctx context.Context, videoID string) error {
	query := `SELECT request_id,tenant_id,video_id,kind,template_group_id,attempts FROM vod_ingest_jobs WHERE status='Pending' AND next_attempt_at<=?`
	args := []any{db.Now()}
	if videoID != "" {
		query += " AND video_id=?"
		args = append(args, videoID)
	}
	rows, err := s.store.db.QueryContext(ctx, query+" ORDER BY next_attempt_at,kind LIMIT 50", args...)
	if err != nil {
		return err
	}
	var jobs []ingestRequest
	for rows.Next() {
		var job ingestRequest
		if err = rows.Scan(&job.id, &job.tenantID, &job.videoID, &job.kind, &job.groupID, &job.attempts); err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, job)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, j := range jobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.dispatchOne(ctx, j); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) dispatchOne(ctx context.Context, j ingestRequest) error {
	res, err := s.store.db.ExecContext(ctx, `UPDATE vod_ingest_jobs SET attempts=attempts+1,next_attempt_at=?,updated_at=?
        WHERE request_id=? AND attempts=? AND status='Pending' AND next_attempt_at<=?`,
		time.Now().Add(2*time.Minute).UnixMilli(), db.Now(), j.id, j.attempts, db.Now())
	if err != nil {
		return err
	}
	if count, _ := res.RowsAffected(); count == 0 {
		return nil
	}
	j.attempts++
	jobID, sendErr := s.submitIngest(ctx, j)
	status, code, next := TaskSubmitted, "", int64(0)
	if j.kind == "transcode" {
		status = TaskSuccess
	} // tracked by vod_transcode_tasks from here
	if sendErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e := openapi.AsError(sendErr)
		code, status = e.Code, TaskFail
		if (e.HTTPStatus >= 500 || e.HTTPStatus == 429) && j.attempts < 5 {
			status = "Pending"
			next = time.Now().Add(callbackBackoff(j.attempts)).UnixMilli()
		}
		s.logger.Warn("vod: post-upload submission failed", "video_id", j.videoID, "kind", j.kind, "attempt", j.attempts, "code", code)
	}
	var failed *TranscodeTask
	var payload string
	if status == TaskFail && j.kind == "transcode" && !openapi.IsCode(sendErr, "InvalidVideo.NotFound") {
		now := time.Now().UTC()
		failed = &TranscodeTask{TaskID: j.id, VideoID: j.videoID, TenantID: j.tenantID, TemplateGroupID: j.groupID, Status: TaskFail, ErrorCode: code, ErrorMessage: "automatic transcode submission failed", FinishedAt: &now}
		payload, err = s.callbackPayload(ctx, j.tenantID, EventTranscodeComplete, map[string]any{
			"VideoId": j.videoID, "TaskId": j.id, "Status": "fail", "ErrorCode": code, "ErrorMessage": failed.ErrorMessage,
		})
		if err != nil {
			return err
		}
	}
	return db.InTx(ctx, s.store.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE vod_ingest_jobs SET status=?,mps_job_id=?,error_code=?,next_attempt_at=?,updated_at=?
           WHERE request_id=? AND status='Pending' AND attempts=?`, status, jobID, code, next, db.Now(), j.id, j.attempts)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 || failed == nil {
			return nil
		}
		if err = insertTranscode(ctx, tx, failed); err != nil {
			return err
		}
		return enqueue(ctx, tx, j.tenantID, EventTranscodeComplete, payload)
	})
}

func (s *Service) submitIngest(ctx context.Context, j ingestRequest) (string, error) {
	if j.kind == "transcode" {
		// A previous process may have saved the task just before exiting.
		if existing, err := s.store.GetTranscodeTask(ctx, j.tenantID, j.id); err == nil {
			return existing.MPSJobID, nil
		} else if !openapi.IsCode(err, "InvalidTaskId.NotFound") {
			return "", err
		}
		task, err := s.SubmitTranscode(ctx, j.tenantID, j.videoID, j.groupID, TranscodeOptions{requestID: j.id})
		if err != nil {
			return "", err
		}
		return task.MPSJobID, nil
	}
	v, err := s.store.GetVideo(ctx, j.tenantID, j.videoID)
	if err != nil {
		return "", err
	}
	st, err := s.store.GetSettings(ctx, j.tenantID)
	if err != nil {
		return "", err
	}
	data := jsonString(map[string]any{"vod": map[string]string{"kind": "mediainfo", "videoId": v.VideoID}})
	return s.mps.ForUser(j.tenantID).SubmitMediaInfo(ctx, v.Bucket, v.SourceKey, st.MPSPipelineID, data, j.id)
}

// Apply only a probe recorded for the same account, video and MPS job.
// A callback racing submission is picked up again by reconciliation.
func (s *Store) applyProbe(ctx context.Context, videoID string, job mpsJob) error {
	if job.JobID == "" || videoID == "" {
		return nil
	}
	state := TaskSubmitted
	switch job.State {
	case "Success":
		if job.MediaInfo == nil {
			return nil
		}
		state = TaskSuccess
	case "Fail", "Canceled":
		state = TaskFail
	}
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE vod_ingest_jobs SET status=?,updated_at=? WHERE tenant_id=? AND video_id=? AND kind='mediainfo' AND mps_job_id=? AND status='Submitted'`,
			state, db.Now(), job.UserID, videoID, job.JobID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 || state != TaskSuccess {
			return nil
		}
		_, err = tx.ExecContext(ctx, `UPDATE vod_videos SET media_info=?,duration=?,updated_at=? WHERE video_id=? AND tenant_id=? AND deleted_at=0`,
			jsonString(job.MediaInfo), job.MediaInfo.DurationSeconds(), db.Now(), videoID, job.UserID)
		return err
	})
}

func (s *Store) activeProbes(ctx context.Context, ids map[int64][]string) error {
	rows, err := s.db.QueryContext(ctx, `SELECT tenant_id,mps_job_id FROM vod_ingest_jobs WHERE status='Submitted' AND kind='mediainfo' AND updated_at<? ORDER BY updated_at LIMIT 100`,
		time.Now().Add(-20*time.Second).UnixMilli())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var tenantID int64
		var id string
		if err := rows.Scan(&tenantID, &id); err != nil {
			return err
		}
		ids[tenantID] = append(ids[tenantID], id)
	}
	return rows.Err()
}
