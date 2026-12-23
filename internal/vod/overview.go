package vod

import "context"

// GetVodOverviewRequest uses the account selected by the gateway.
type GetVodOverviewRequest struct{}

type GetVodOverviewResponse struct {
	// Non-deleted videos, including pending uploads.
	VideoCount     int64 `json:"VideoCount"`
	PendingUploads int64 `json:"PendingUploads"`
	// Transcode and snapshot jobs that have not reached a terminal state.
	ActiveJobs int64 `json:"ActiveJobs"`
	// Current total for source files, renditions, images and attachments.
	StorageBytes int64 `json:"StorageBytes"`
	// Zero means unlimited.
	StorageQuotaBytes int64 `json:"StorageQuotaBytes"`
	// Total output duration for the current month in UTC.
	TranscodeSeconds float64 `json:"TranscodeSeconds"`
	// Zero means unlimited.
	TranscodeQuotaSeconds int64 `json:"TranscodeQuotaSeconds"`
	EnabledDomains        int64 `json:"EnabledDomains"`
	FailedCallbacks       int64 `json:"FailedCallbacks"`
}

func (s *Store) overview(ctx context.Context, id int64) (*GetVodOverviewResponse, error) {
	var out GetVodOverviewResponse
	err := s.db.QueryRowContext(ctx, `SELECT
        (SELECT COUNT(*) FROM vod_videos WHERE tenant_id=? AND deleted_at=0),
        (SELECT COUNT(*) FROM vod_videos WHERE tenant_id=? AND deleted_at=0 AND status='Uploading'),
        (SELECT COUNT(*) FROM vod_transcode_tasks WHERE tenant_id=? AND status IN ('Submitted','Processing'))+
        (SELECT COUNT(*) FROM vod_snapshot_jobs WHERE tenant_id=? AND status IN ('Submitted','Processing')),
        (SELECT COUNT(*) FROM vod_domains WHERE tenant_id=? AND status='Enabled'),
        (SELECT COUNT(*) FROM vod_callbacks WHERE tenant_id=? AND status='Failed'),
        quota_storage_bytes, quota_transcode_seconds FROM vod_tenant_settings WHERE tenant_id=?`, id, id, id, id, id, id, id).
		Scan(&out.VideoCount, &out.PendingUploads, &out.ActiveJobs, &out.EnabledDomains, &out.FailedCallbacks, &out.StorageQuotaBytes, &out.TranscodeQuotaSeconds)
	if err != nil {
		return nil, err
	}
	if out.StorageBytes, err = s.StorageBytes(ctx, id); err != nil {
		return nil, err
	}
	if out.TranscodeSeconds, err = s.MonthTranscodeSeconds(ctx, id); err != nil {
		return nil, err
	}
	return &out, nil
}
