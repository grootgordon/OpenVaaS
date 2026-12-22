package vod

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/httpx"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// UploadURLItem is one entry of UploadMediaByURL.
type UploadURLItem struct {
	SourceURL       string
	Title           string
	FileName        string
	CategoryID      int64
	Tags            string
	Description     string
	CoverURL        string
	TemplateGroupID int64
}

// UploadMediaByURL registers pull-from-URL upload jobs.
func (s *Service) UploadMediaByURL(ctx context.Context, tenantID int64, items []UploadURLItem, defaultGroupID int64, userData string) ([]string, error) {
	if len(items) == 0 {
		return nil, openapi.MissingParameter("UploadURLs")
	}
	if len(items) > 20 {
		return nil, openapi.InvalidParameter("at most 20 URLs per request")
	}
	if _, err := s.Settings(ctx, tenantID); err != nil {
		return nil, err
	}
	var ids []string
	var jobs []*URLUploadJob
	for i, it := range items {
		if strings.TrimSpace(it.SourceURL) == "" {
			return nil, openapi.MissingParameter(fmt.Sprintf("UploadURLs.%d.SourceURL", i+1))
		}
		if _, err := s.checkURL(ctx, "SourceURL", it.SourceURL); err != nil {
			return nil, err
		}
		if it.CategoryID != 0 {
			if _, err := s.store.GetCategory(ctx, tenantID, it.CategoryID); err != nil {
				return nil, err
			}
		}
		groupID := it.TemplateGroupID
		if groupID == 0 {
			groupID = defaultGroupID
		}
		if groupID != 0 {
			if _, err := s.store.GetTemplateGroup(ctx, tenantID, groupID); err != nil {
				return nil, err
			}
		}
		job := &URLUploadJob{
			JobID: idgen.Hex(16), TenantID: tenantID, SourceURL: it.SourceURL, FileName: it.FileName, Title: it.Title, CategoryID: it.CategoryID,
			Tags: parseTags(it.Tags), Description: it.Description, CoverURL: it.CoverURL, TemplateGroupID: groupID,
			UserData: userData, Status: "Pending",
		}
		jobs = append(jobs, job)
		ids = append(ids, job.JobID)
	}
	if err := s.store.createURLUploadJobs(ctx, jobs); err != nil {
		return nil, err
	}
	return ids, nil
}

func (s *Service) GetURLUploadInfo(ctx context.Context, tenantID int64, jobIDs []string) ([]URLUploadJob, error) {
	out := make([]URLUploadJob, 0, len(jobIDs))
	for _, id := range jobIDs {
		j, err := s.store.GetURLUploadJob(ctx, tenantID, id)
		if err != nil {
			if isNotFoundCode(err, "InvalidUploadJobId.NotFound") {
				continue
			}
			return nil, err
		}
		out = append(out, *j)
	}
	return out, nil
}

func (s *Service) checkURL(ctx context.Context, field, raw string) (*url.URL, error) {
	u, err := httpx.OutboundURL(ctx, raw, s.cfg.Upload.AllowPrivateURLs)
	if errors.Is(err, httpx.ErrPrivateAddress) {
		return nil, openapi.Forbidden("%s must use a public network address", field)
	}
	if err != nil {
		return nil, openapi.InvalidParameter("%s: %v", field, err)
	}
	return u, nil
}

// URLUploadTimeout bounds a single pull download.
const URLUploadTimeout = 2 * time.Hour

// ProcessURLUploads runs one pass over pending pull jobs.
func (s *Service) ProcessURLUploads(ctx context.Context) error {
	jobs, err := s.store.ListPendingURLUploadJobs(ctx, 10)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		job.ClaimID = idgen.Hex(16)
		claimed, err := s.store.claimPull(ctx, job)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		if err := s.processURLUpload(ctx, job); err != nil {
			s.logger.Warn("vod: URL upload failed", "job_id", job.JobID, "error", err)
		}
	}
	return nil
}

// Pull jobs may take hours. Renew the claim while streaming, then let a
// replacement worker take over if this process stops making progress.
func (s *Service) processURLUpload(parent context.Context, job URLUploadJob) error {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func(claim URLUploadJob) {
		defer close(done)
		ticker := time.NewTicker(pullLease / 4)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.store.renewPull(ctx, claim) {
					cancel()
					return
				}
			}
		}
	}(job)
	defer func() { cancel(); <-done }()
	fail := func(code string, cause error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if code == "InternalError" {
			cause = errors.New("the pull job could not be completed")
		}
		job.VideoID, job.Status, job.Code, job.Message = "", TaskFail, code, cause.Error()
		payload, err := s.callbackPayload(ctx, job.TenantID, EventURLUploadComplete, map[string]any{
			"UploadJobId": job.JobID, "SourceURL": safeSource(job.SourceURL), "Status": "fail", "ErrorCode": code, "ErrorMessage": job.Message,
		})
		if err != nil {
			return err
		}
		return s.store.finishPull(ctx, job, nil, 0, payload, uploadEffects{})
	}
	if err := s.ident.ValidateDelegatedUser(ctx, job.TenantID); err != nil {
		return fail("Forbidden", errors.New("account is unavailable"))
	}
	st, err := s.Settings(ctx, job.TenantID)
	if err != nil {
		return fail("InternalError", err)
	}
	u, err := s.checkURL(ctx, "SourceURL", job.SourceURL)
	if err != nil {
		return fail("InvalidParameter", err)
	}
	name := job.FileName
	if name == "" {
		name = path.Base(u.Path)
	}
	ext := extOf(name)
	if !videoExts[ext] || ext == "m3u8" {
		return fail("InvalidParameter", errors.New("set FileName to a supported video file name"))
	}

	dlCtx, stopDownload := context.WithTimeout(ctx, URLUploadTimeout)
	defer stopDownload()
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fail("InvalidParameter", errors.New("invalid SourceURL"))
	}
	client := &http.Client{
		Timeout:   URLUploadTimeout,
		Transport: s.outbound,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			_, err := s.checkURL(r.Context(), "SourceURL", r.URL.String())
			return err
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return fail("DownloadFailed", errors.New("could not download the source video"))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fail("DownloadFailed", fmt.Errorf("source returned HTTP %d", resp.StatusCode))
	}
	if resp.ContentLength > s.cfg.Upload.MaxSize {
		return fail("QuotaExceeded.Storage", fmt.Errorf("source is larger than the maximum upload size"))
	}
	if err := s.checkStorageQuota(ctx, st, resp.ContentLength); err != nil {
		return fail("QuotaExceeded.Storage", err)
	}

	store, err := s.objectStore(st)
	if err != nil {
		return fail("InternalError", err)
	}
	id := idgen.Hex(16)
	key := fmt.Sprintf("video/%s/source.%s", id, ext)
	info, err := store.Put(dlCtx, st.Bucket, key, io.LimitReader(resp.Body, s.cfg.Upload.MaxSize+1), resp.ContentLength, storage.PutOptions{})
	if err != nil {
		return fail("InternalError", err)
	}
	published := false
	defer func() {
		if published {
			return
		}
		// Never delete an object whose commit succeeded but whose client
		// lost the acknowledgement.
		clean, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer stop()
		current, err := s.store.GetURLUploadJob(clean, job.TenantID, job.JobID)
		if err == nil && current.VideoID != id {
			_ = store.Delete(clean, st.Bucket, key)
		}
	}()
	if info.Size <= 0 {
		return fail("DownloadFailed", errors.New("source video was empty"))
	}
	if info.Size > s.cfg.Upload.MaxSize {
		return fail("QuotaExceeded.Storage", fmt.Errorf("source is larger than the maximum upload size"))
	}
	title := job.Title
	if title == "" {
		title = strings.TrimSuffix(path.Base(name), path.Ext(name))
	}
	v := &Video{
		VideoID: id, TenantID: job.TenantID, Title: title, Description: job.Description, CategoryID: job.CategoryID,
		Tags: job.Tags, CoverKey: job.CoverURL, Status: StatusNormal, Bucket: st.Bucket, SourceKey: key, SourceSize: info.Size, SourceETag: info.ETag,
		TemplateGroupID: job.TemplateGroupID, UserData: job.UserData,
	}
	if err := s.ident.ValidateDelegatedUser(ctx, job.TenantID); err != nil {
		return fail("Forbidden", errors.New("account is unavailable"))
	}
	job.VideoID, job.Status, job.Code, job.Message = id, TaskSuccess, "", ""
	payload, err := s.callbackPayload(ctx, job.TenantID, EventURLUploadComplete, map[string]any{
		"UploadJobId": job.JobID, "SourceURL": safeSource(job.SourceURL), "VideoId": id, "Status": "success", "Size": info.Size,
	})
	if err != nil {
		return err
	}
	effects, err := s.videoEffects(ctx, v, info.Size)
	if err != nil {
		return err
	}
	if err = s.store.finishPull(ctx, job, v, st.QuotaStorageBytes, payload, effects); err != nil {
		if openapi.IsCode(err, "QuotaExceeded.Storage") {
			return fail("QuotaExceeded.Storage", err)
		}
		return err
	}
	published = true
	s.afterVideoUploaded(parent, v.VideoID)
	return nil
}

// Do not forward a temporary source credential to log readers or webhooks.
func safeSource(value string) string {
	u, err := url.Parse(value)
	if err != nil {
		return ""
	}
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.User = nil
	return u.String()
}
