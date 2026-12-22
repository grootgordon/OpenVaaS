package vod

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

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
	for i, it := range items {
		if strings.TrimSpace(it.SourceURL) == "" {
			return nil, openapi.MissingParameter(fmt.Sprintf("UploadURLs.%d.SourceURL", i+1))
		}
		if _, err := s.checkURL(ctx, it.SourceURL); err != nil {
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
		if err := s.store.CreateURLUploadJob(ctx, job); err != nil {
			return nil, err
		}
		ids = append(ids, job.JobID)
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

// checkURL validates a pull URL and blocks requests to private network
// addresses unless explicitly allowed (SSRF protection).
func (s *Service) checkURL(ctx context.Context, raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil, openapi.InvalidParameter("SourceURL %q is not a valid URL", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, openapi.InvalidParameter("SourceURL must use http or https")
	}
	if s.cfg.Upload.AllowPrivateURLs {
		return u, nil
	}
	host := u.Hostname()
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, openapi.InvalidParameter("SourceURL host %q cannot be resolved", host)
	}
	for _, ip := range ips {
		if isPrivateIP(ip.IP) {
			return nil, openapi.Forbidden("SourceURL host %q resolves to a private or loopback address", host)
		}
	}
	return u, nil
}

func isPrivateIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast()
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
		claimed, err := s.store.ClaimURLUploadJob(ctx, job.JobID)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		if err := s.processURLUpload(ctx, job); err != nil {
			s.logger.Warn("vod: URL upload failed", "job_id", job.JobID, "url", job.SourceURL, "error", err)
		}
	}
	return nil
}

func (s *Service) processURLUpload(ctx context.Context, job URLUploadJob) error {
	fail := func(code string, err error) error {
		job.Status, job.Code, job.Message = TaskFail, code, err.Error()
		if e := s.store.UpdateURLUploadJob(ctx, &job); e != nil {
			return e
		}
		s.emit(ctx, job.TenantID, EventURLUploadComplete, map[string]any{
			"UploadJobId": job.JobID, "SourceURL": job.SourceURL, "Status": "fail", "ErrorCode": code, "ErrorMessage": err.Error(),
		})
		return nil
	}
	st, err := s.Settings(ctx, job.TenantID)
	if err != nil {
		return fail("InternalError", err)
	}
	u, err := s.checkURL(ctx, job.SourceURL)
	if err != nil {
		return fail("InvalidParameter", err)
	}
	name := job.FileName
	if name == "" {
		name = path.Base(u.Path)
	}
	ext := extOf(name)
	if !videoExts[ext] || ext == "m3u8" {
		return fail("InvalidParameter", fmt.Errorf("cannot determine a supported video extension from %q; set FileName", name))
	}

	dlCtx, cancel := context.WithTimeout(ctx, URLUploadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, job.SourceURL, nil)
	if err != nil {
		return fail("InvalidParameter", err)
	}
	client := &http.Client{
		Timeout: URLUploadTimeout,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			_, err := s.checkURL(r.Context(), r.URL.String())
			return err
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return fail("DownloadFailed", err)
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
	info, err := store.Put(ctx, st.Bucket, key, io.LimitReader(resp.Body, s.cfg.Upload.MaxSize+1), resp.ContentLength, storage.PutOptions{})
	if err != nil {
		return fail("InternalError", err)
	}
	if info.Size > s.cfg.Upload.MaxSize {
		_ = store.Delete(ctx, st.Bucket, key)
		return fail("QuotaExceeded.Storage", fmt.Errorf("source is larger than the maximum upload size"))
	}
	title := job.Title
	if title == "" {
		title = strings.TrimSuffix(path.Base(name), path.Ext(name))
	}
	v := &Video{
		VideoID: id, TenantID: job.TenantID, Title: title, Description: job.Description, CategoryID: job.CategoryID,
		Tags: job.Tags, Status: StatusNormal, Bucket: st.Bucket, SourceKey: key, SourceSize: info.Size, SourceETag: info.ETag,
		TemplateGroupID: job.TemplateGroupID, UserData: job.UserData,
	}
	if err := s.store.CreateVideo(ctx, v); err != nil {
		return fail("InternalError", err)
	}
	job.VideoID, job.Status, job.Code, job.Message = id, TaskSuccess, "", ""
	if err := s.store.UpdateURLUploadJob(ctx, &job); err != nil {
		return err
	}
	s.afterVideoUploaded(ctx, st, v)
	s.emit(ctx, job.TenantID, EventURLUploadComplete, map[string]any{
		"UploadJobId": job.JobID, "SourceURL": job.SourceURL, "VideoId": id, "Status": "success", "Size": info.Size,
	})
	return nil
}
