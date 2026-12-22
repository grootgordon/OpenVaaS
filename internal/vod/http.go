package vod

import (
	"context"
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
	"github.com/grootgordon/OpenVaaS/pkg/webhook"
)

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	e := openapi.AsError(err)
	status := e.HTTPStatus
	if status == 0 {
		status = http.StatusInternalServerError
	}
	writeJSON(w, status, map[string]any{"RequestId": idgen.RequestID(), "Code": e.Code, "Message": e.Message})
}

func (s *Server) requireInternalToken(r *http.Request) error {
	got := r.Header.Get("X-Internal-Token")
	if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.Security.InternalToken)) != 1 {
		return openapi.Forbidden("invalid internal token")
	}
	return nil
}

// ---------------------------------------------------------------- upload gateway

func uploadToken(r *http.Request) string {
	if t := r.URL.Query().Get("token"); t != "" {
		return t
	}
	if t := r.Header.Get("X-Upload-Token"); t != "" {
		return t
	}
	if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
		return strings.TrimSpace(a[7:])
	}
	return ""
}

func partKey(key string, n int) string { return fmt.Sprintf("%s.part.%05d", key, n) }

type multiReadCloser struct {
	io.Reader
	closers []io.Closer
}

func (m *multiReadCloser) Close() error {
	var first error
	for _, c := range m.closers {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// handleUpload streams an upload into the object store.
//
//	PUT  /upload/{kind}/{id}?token=...            raw body
//	POST /upload/{kind}/{id}?token=...            multipart form (field "file") or raw body
//	PUT  /upload/{kind}/{id}?token=...&part=N&parts=M   chunk N of M
//	POST /upload/{kind}/{id}/complete?token=...&parts=M  assemble chunks and finalize
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if kind != KindVideo && kind != KindImage && kind != KindAttached {
		writeError(w, r, openapi.NotFound("InvalidUploadKind", "upload kind %q is not supported", kind))
		return
	}
	sess, err := s.svc.AuthorizeUpload(r.Context(), kind, id, uploadToken(r))
	if err != nil {
		writeError(w, r, err)
		return
	}
	st, err := s.svc.Settings(r.Context(), sess.TenantID)
	if err != nil {
		writeError(w, r, err)
		return
	}
	store, err := s.svc.objectStore(st)
	if err != nil {
		writeError(w, r, err)
		return
	}
	q := r.URL.Query()

	if r.Method == http.MethodPost && r.URL.Path == "/upload/"+kind+"/"+id+"/complete" {
		s.completeParts(w, r, store, sess, q.Get("parts"))
		return
	}

	var body io.Reader = r.Body
	if r.Method == http.MethodPost && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			writeError(w, r, openapi.InvalidParameter("failed to parse multipart form: %v", err))
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			writeError(w, r, openapi.MissingParameter("file"))
			return
		}
		defer f.Close()
		body = f
	}
	size := r.ContentLength
	if size > s.cfg.Upload.MaxSize {
		writeError(w, r, openapi.NewError("EntityTooLarge", http.StatusRequestEntityTooLarge, "upload exceeds the maximum size of %d bytes", s.cfg.Upload.MaxSize))
		return
	}
	if s.cfg.Upload.MaxSize > 0 {
		body = io.LimitReader(body, s.cfg.Upload.MaxSize+1)
	}
	var digest io.Writer
	var hasher = md5.New()
	if want := r.Header.Get("Content-MD5"); want != "" {
		digest = hasher
		body = io.TeeReader(body, digest)
	}

	key := sess.ObjectKey
	if p := q.Get("part"); p != "" {
		n, err1 := strconv.Atoi(p)
		total, err2 := strconv.Atoi(q.Get("parts"))
		if err1 != nil || err2 != nil || n < 1 || total < 1 || n > total || total > 10000 {
			writeError(w, r, openapi.InvalidParameter("part and parts must be valid positive integers"))
			return
		}
		key = partKey(sess.ObjectKey, n)
	}
	info, err := store.Put(r.Context(), sess.Bucket, key, body, size, storage.PutOptions{})
	if err != nil {
		writeError(w, r, openapi.InternalError("failed to store upload: %v", err))
		return
	}
	if info.Size > s.cfg.Upload.MaxSize {
		_ = store.Delete(r.Context(), sess.Bucket, key)
		writeError(w, r, openapi.NewError("EntityTooLarge", http.StatusRequestEntityTooLarge, "upload exceeds the maximum size of %d bytes", s.cfg.Upload.MaxSize))
		return
	}
	if digest != nil && !strings.EqualFold(hex.EncodeToString(hasher.Sum(nil)), strings.TrimSpace(r.Header.Get("Content-MD5"))) {
		_ = store.Delete(r.Context(), sess.Bucket, key)
		writeError(w, r, openapi.InvalidParameter("Content-MD5 does not match the uploaded data"))
		return
	}
	if q.Get("part") != "" {
		writeJSON(w, http.StatusOK, map[string]any{"RequestId": idgen.RequestID(), "Id": id, "Part": q.Get("part"), "Size": info.Size})
		return
	}
	if r.Method == http.MethodPost && q.Get("complete") == "false" {
		writeJSON(w, http.StatusOK, map[string]any{"RequestId": idgen.RequestID(), "Id": id, "Size": info.Size, "Status": "Uploaded"})
		return
	}
	if err := s.svc.CompleteUpload(r.Context(), sess); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"RequestId": idgen.RequestID(), "Id": id, "Kind": kind, "Object": sess.ObjectKey, "Size": info.Size,
		"ETag": info.ETag, "Status": "Completed",
	})
}

// completeParts concatenates uploaded chunks into the final object.
func (s *Server) completeParts(w http.ResponseWriter, r *http.Request, store storage.Store, sess *UploadSession, partsParam string) {
	total, err := strconv.Atoi(partsParam)
	if err != nil || total < 1 || total > 10000 {
		writeError(w, r, openapi.InvalidParameter("parts must be a positive integer"))
		return
	}
	var readers []io.Reader
	var closers []io.Closer
	var size int64
	for n := 1; n <= total; n++ {
		rc, info, err := store.Get(r.Context(), sess.Bucket, partKey(sess.ObjectKey, n), storage.GetOptions{})
		if err != nil {
			for _, c := range closers {
				c.Close()
			}
			if errors.Is(err, storage.ErrNotFound) {
				writeError(w, r, openapi.NotFound("InvalidUpload.PartNotFound", "part %d has not been uploaded", n))
				return
			}
			writeError(w, r, openapi.InternalError("failed to read part %d: %v", n, err))
			return
		}
		readers = append(readers, rc)
		closers = append(closers, rc)
		size += info.Size
	}
	mr := &multiReadCloser{Reader: io.MultiReader(readers...), closers: closers}
	info, err := store.Put(r.Context(), sess.Bucket, sess.ObjectKey, mr, size, storage.PutOptions{})
	mr.Close()
	if err != nil {
		writeError(w, r, openapi.InternalError("failed to assemble upload: %v", err))
		return
	}
	for n := 1; n <= total; n++ {
		_ = store.Delete(r.Context(), sess.Bucket, partKey(sess.ObjectKey, n))
	}
	if err := s.svc.CompleteUpload(r.Context(), sess); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"RequestId": idgen.RequestID(), "Id": sess.ID, "Kind": sess.Kind, "Object": sess.ObjectKey,
		"Size": info.Size, "ETag": info.ETag, "Status": "Completed",
	})
}

// ---------------------------------------------------------------- public play info

// handlePlayInfo serves play information for a PlayAuth token (no access
// key required): GET /api/playinfo?playauth=...
func (s *Server) handlePlayInfo(w http.ResponseWriter, r *http.Request) {
	auth := r.URL.Query().Get("playauth")
	if auth == "" {
		writeError(w, r, openapi.MissingParameter("playauth"))
		return
	}
	res, err := s.svc.PlayInfoFromAuth(r.Context(), auth)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"RequestId": idgen.RequestID(), "VideoBase": res.VideoBase, "PlayInfoList": res.PlayInfoList, "Total": res.Total,
	})
}

// ---------------------------------------------------------------- internal: MPS callback

// handleMPSCallback receives signed job completion events from MPS.
func (s *Server) handleMPSCallback(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		writeError(w, r, openapi.InvalidParameter("failed to read request body"))
		return
	}
	if !webhook.Verify(s.cfg.MPS.CallbackSecret, r.Header.Get(webhook.HeaderTimestamp), body,
		r.Header.Get(webhook.HeaderSignature), time.Now(), 5*time.Minute) {
		writeError(w, r, openapi.Forbidden("callback signature is not valid"))
		return
	}
	var env struct {
		Events []mpsJob `json:"Events"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		writeError(w, r, openapi.InvalidParameter("callback body is not valid JSON: %v", err))
		return
	}
	ctx := context.WithoutCancel(r.Context())
	for _, job := range env.Events {
		if err := s.svc.ApplyMPSJob(ctx, job); err != nil {
			s.logger.Error("vod: failed to apply MPS callback", "job_id", job.JobID, "error", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"RequestId": idgen.RequestID(), "Accepted": len(env.Events)})
}

// ---------------------------------------------------------------- internal: edge sync

func (s *Server) handleEdgeDomains(w http.ResponseWriter, r *http.Request) {
	if err := s.requireInternalToken(r); err != nil {
		writeError(w, r, err)
		return
	}
	domains, version, err := s.svc.EdgeDomains(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"Version": version, "Domains": domains})
}

func (s *Server) handleEdgeTasks(w http.ResponseWriter, r *http.Request) {
	if err := s.requireInternalToken(r); err != nil {
		writeError(w, r, err)
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	tasks, maxID, err := s.svc.EdgeTasks(r.Context(), since, limit)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if tasks == nil {
		tasks = []EdgeTask{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"Tasks": tasks, "MaxId": maxID})
}

func (s *Server) handleEdgeAck(w http.ResponseWriter, r *http.Request) {
	if err := s.requireInternalToken(r); err != nil {
		writeError(w, r, err)
		return
	}
	var in struct {
		Ids []int64 `json:"Ids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, r, openapi.InvalidParameter("invalid JSON body: %v", err))
		return
	}
	if err := s.svc.AckEdgeTasks(r.Context(), in.Ids); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"Acked": len(in.Ids)})
}

func (s *Server) handleEdgeUsage(w http.ResponseWriter, r *http.Request) {
	if err := s.requireInternalToken(r); err != nil {
		writeError(w, r, err)
		return
	}
	var in struct {
		Usage []DomainUsage `json:"Usage"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in); err != nil {
		writeError(w, r, openapi.InvalidParameter("invalid JSON body: %v", err))
		return
	}
	if err := s.svc.ReportEdgeUsage(r.Context(), in.Usage); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"Accepted": len(in.Usage)})
}
