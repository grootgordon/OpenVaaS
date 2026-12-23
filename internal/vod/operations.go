package vod

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

type ListURLUploadJobsRequest struct {
	// Optional exact job ID.
	UploadJobID string `json:"UploadJobId"`
	PageRequest
}

type ListURLUploadJobsResponse struct {
	URLUploadInfoList []URLUploadInfo `json:"URLUploadInfoList"`
	PageResult
}

type ListVodCallbacksRequest struct {
	// Pending, Success or Failed. Omit to list every status.
	Status string `json:"Status"`
	PageRequest
}

type ListVodCallbacksResponse struct {
	CallbackList []CallbackInfo `json:"CallbackList"`
	PageResult
}

// CallbackInfo contains delivery metadata only. The payload can contain
// short-lived credentials and is deliberately absent from the public log.
type CallbackInfo struct {
	CallbackID string `json:"CallbackId"`
	EventType  string `json:"EventType"`
	// RequestId in the event body. Remains stable through retries.
	EventID          string    `json:"EventId"`
	VideoID          string    `json:"VideoId,omitempty"`
	Status           string    `json:"Status"`
	Attempts         int       `json:"Attempts"`
	ErrorMessage     string    `json:"ErrorMessage,omitempty"`
	CreationTime     time.Time `json:"CreationTime"`
	ModificationTime time.Time `json:"ModificationTime"`
}

type RetryVodCallbackRequest struct {
	// ID of a failed delivery from ListVodCallbacks.
	CallbackID openapi.FlexInt64 `json:"CallbackId" validate:"required"`
}
type RetryVodCallbackResponse struct {
	CallbackID string `json:"CallbackId"`
}

func urlUploadInfo(j URLUploadJob, hideQuery bool) URLUploadInfo {
	if hideQuery {
		j.SourceURL = safeSource(j.SourceURL)
	}
	return URLUploadInfo{UploadJobID: j.JobID, SourceURL: j.SourceURL, Title: j.Title, Status: strings.ToLower(j.Status), VideoID: j.VideoID, ErrorCode: j.Code, ErrorMessage: j.Message, CreationTime: j.CreatedAt, FinishTime: j.UpdatedAt}
}

func (s *Store) listPulls(ctx context.Context, tenantID int64, id string, page, size int) (*ListURLUploadJobsResponse, error) {
	out := &ListURLUploadJobsResponse{URLUploadInfoList: []URLUploadInfo{}, PageResult: PageResult{PageNo: page, PageSize: size}}
	where := "tenant_id=?"
	args := []any{tenantID}
	if id != "" {
		where += " AND job_id=?"
		args = append(args, id)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(1) FROM vod_url_upload_jobs WHERE "+where, args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+urlJobCols+` FROM vod_url_upload_jobs WHERE `+where+` ORDER BY created_at DESC,job_id DESC LIMIT ? OFFSET ?`, append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		job, err := s.scanURLJob(rows)
		if err != nil {
			return nil, err
		}
		out.URLUploadInfoList = append(out.URLUploadInfoList, urlUploadInfo(*job, true))
	}
	return out, rows.Err()
}

func (s *Store) listCallbacks(ctx context.Context, tenantID int64, status string, page, size int) (*ListVodCallbacksResponse, error) {
	out := &ListVodCallbacksResponse{CallbackList: []CallbackInfo{}, PageResult: PageResult{PageNo: page, PageSize: size}}
	where := "tenant_id=?"
	args := []any{tenantID}
	if status != "" {
		if status != "Failed" && status != "Pending" && status != "Success" {
			return nil, openapi.InvalidParameter("Status must be Pending, Failed or Success")
		}
		where += " AND status=?"
		args = append(args, status)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(1) FROM vod_callbacks WHERE "+where, args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,event_type,payload,status,attempts,last_error,created_at,updated_at FROM vod_callbacks WHERE `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c CallbackInfo
		var payload, last string
		var created, modified int64
		if err := rows.Scan(&c.CallbackID, &c.EventType, &payload, &c.Status, &c.Attempts, &last, &created, &modified); err != nil {
			return nil, err
		}
		var event struct {
			RequestID string `json:"RequestId"`
			VideoID   string `json:"VideoId"`
		}
		if json.Unmarshal([]byte(payload), &event) == nil {
			c.EventID, c.VideoID = event.RequestID, event.VideoID
		}
		c.CreationTime, c.ModificationTime = db.Time(created), db.Time(modified)
		// Historic errors may contain callback URLs or response bodies.
		if last != "" {
			c.ErrorMessage = "delivery failed"
			if v, ok := strings.CutPrefix(last, "webhook: callback returned HTTP "); ok && len(v) >= 3 {
				if code, err := strconv.Atoi(v[:3]); err == nil && code >= 100 && code <= 599 {
					c.ErrorMessage = "HTTP " + v[:3]
				}
			}
		}
		out.CallbackList = append(out.CallbackList, c)
	}
	return out, rows.Err()
}

func (s *Store) retryCallback(ctx context.Context, tenantID, id int64) error {
	now := db.Now()
	result, err := s.db.ExecContext(ctx, `UPDATE vod_callbacks SET status='Pending',attempts=0,next_retry_at=?,updated_at=?,last_error=''
        WHERE tenant_id=? AND id=? AND status='Failed'`, now, now, tenantID, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return openapi.Conflict("InvalidCallback.Status", "a failed callback belonging to this account is required")
	}
	return nil
}
