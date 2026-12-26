package vod

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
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
	w.Header().Set("Cache-Control", "no-store")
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

// partReader opens one part at a time even for a 10,000-part upload.
type partReader struct {
	ctx     context.Context
	store   storage.Store
	session *UploadSession
	current io.ReadCloser
	keys    []string
	next    int
}

func (m *partReader) Read(p []byte) (int, error) {
	for {
		if m.current == nil {
			if m.next >= len(m.keys) {
				return 0, io.EOF
			}
			r, _, err := m.store.Get(m.ctx, m.session.Bucket, m.keys[m.next], storage.GetOptions{})
			if err != nil {
				return 0, err
			}
			m.current = r
			m.next++
		}
		n, err := m.current.Read(p)
		if err != io.EOF {
			return n, err
		}
		if closeErr := m.Close(); closeErr != nil {
			return n, closeErr
		}
		if n > 0 {
			return n, nil
		}
	}
}
func (m *partReader) Close() error {
	if m.current == nil {
		return nil
	}
	r := m.current
	m.current = nil
	return r.Close()
}

// handleUpload streams raw bodies or multipart forms. The upload ticket
// travels in X-Upload-Token. A chunk uses ?part=N&parts=M and finalization
// uses POST /upload/{kind}/{id}/complete?parts=M.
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
	completing := strings.HasSuffix(r.URL.Path, "/complete")
	if completing || q.Get("part") == "" {
		if err := s.store.claimUpload(r.Context(), sess); err != nil {
			writeError(w, r, err)
			return
		}
		defer func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
			defer cancel()
			if err := s.store.releaseUpload(ctx, sess); err != nil {
				s.logger.Error("vod: upload release failed", "id", id, "error", err)
			}
		}()
	}
	if completing {
		s.completeParts(w, r, store, sess, q.Get("parts"))
		return
	}

	size := r.ContentLength
	var body io.Reader = r.Body
	if r.Method == http.MethodPost && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, s.cfg.Upload.MaxSize+(1<<20))
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			var limit *http.MaxBytesError
			if errors.As(err, &limit) {
				writeError(w, r, openapi.NewError("EntityTooLarge", 413, "multipart body too large"))
				return
			}
			writeError(w, r, openapi.InvalidParameter("failed to parse multipart form: %v", err))
			return
		}
		f, header, err := r.FormFile("file")
		if err != nil {
			writeError(w, r, openapi.MissingParameter("file"))
			return
		}
		defer f.Close()
		body = f
		size = header.Size
	}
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
	var part *uploadPart
	var partHash = sha256.New()
	var published bool
	if p := q.Get("part"); p != "" {
		n, err1 := strconv.Atoi(p)
		total, err2 := strconv.Atoi(q.Get("parts"))
		if err1 != nil || err2 != nil || n < 1 || total < 1 || n > total || total > 10000 {
			writeError(w, r, openapi.InvalidParameter("part and parts must be valid positive integers"))
			return
		}
		part, err = s.store.stagePart(r.Context(), sess, n)
		if err != nil {
			writeError(w, r, err)
			return
		}
		key = part.key
		body = io.TeeReader(body, partHash)
		defer func() {
			if published {
				return
			}
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
			defer cancel()
			if err := s.store.abandonPart(ctx, sess, part); err != nil {
				s.logger.Warn("vod: failed to retire incomplete part", "id", sess.ID, "part", n, "error", err)
			}
		}()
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
	if part != nil {
		if err := s.store.publishPart(r.Context(), sess, part, info.Size, s.cfg.Upload.MaxSize, hex.EncodeToString(partHash.Sum(nil))); err != nil {
			writeError(w, r, err)
			return
		}
		published = true
		writeJSON(w, http.StatusOK, map[string]any{"RequestId": idgen.RequestID(), "Id": id, "Part": q.Get("part"), "Size": info.Size})
		return
	}
	if q.Get("complete") == "false" {
		writeJSON(w, http.StatusOK, map[string]any{"RequestId": idgen.RequestID(), "Id": id, "Size": info.Size, "Status": "Uploaded"})
		return
	}
	if err := s.svc.CompleteUpload(r.Context(), sess); err != nil {
		s.discardUncommitted(r.Context(), store, sess)
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"RequestId": idgen.RequestID(), "Id": id, "Kind": kind, "Object": sess.ObjectKey, "Size": info.Size,
		"ETag": info.ETag, "Status": "Completed",
	})
}

func (s *Server) discardUncommitted(parent context.Context, store storage.Store, sess *UploadSession) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	if s.store.canDiscardUpload(ctx, sess) {
		if err := store.Delete(ctx, sess.Bucket, sess.ObjectKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			s.logger.Warn("vod: failed to remove an uncommitted object", "id", sess.ID, "error", err)
		}
	}
}

// completeParts concatenates uploaded chunks into the final object.
func (s *Server) completeParts(w http.ResponseWriter, r *http.Request, store storage.Store, sess *UploadSession, partsParam string) {
	total, err := strconv.Atoi(partsParam)
	if err != nil || total < 1 || total > 10000 {
		writeError(w, r, openapi.InvalidParameter("parts must be a positive integer"))
		return
	}
	keys, err := s.store.readyParts(r.Context(), sess, total)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var size int64
	for i, key := range keys {
		n := i + 1
		part, err := store.Head(r.Context(), sess.Bucket, key)
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				writeError(w, r, openapi.NotFound("InvalidUpload.PartNotFound", "part %d has not been uploaded", n))
			} else {
				writeError(w, r, openapi.InternalError("failed to read part %d: %v", n, err))
			}
			return
		}
		if part.Size > s.cfg.Upload.MaxSize-size {
			writeError(w, r, openapi.NewError("EntityTooLarge", 413, "combined upload exceeds the maximum size"))
			return
		}
		size += part.Size
	}
	if sess.ExpectedSize > 0 && sess.ExpectedSize != size {
		writeError(w, r, openapi.InvalidParameter("combined upload size does not match FileSize"))
		return
	}
	mr := &partReader{ctx: r.Context(), session: sess, store: store, keys: keys}
	info, err := store.Put(r.Context(), sess.Bucket, sess.ObjectKey, mr, size, storage.PutOptions{})
	mr.Close()
	if err != nil {
		writeError(w, r, openapi.InternalError("failed to assemble upload: %v", err))
		return
	}
	if err := s.svc.CompleteUpload(r.Context(), sess); err != nil {
		s.discardUncommitted(r.Context(), store, sess)
		writeError(w, r, err)
		return
	}
	// The transaction has retired the manifest. Reclaim chunks now, and
	// let the periodic collector retry any interrupted or failed deletions.
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.svc.collectRetiredParts(ctx, sess); err != nil {
		s.logger.Warn("vod: deferred chunk cleanup", "id", sess.ID, "error", err)
	}
	for i, key := range keys {
		if key == partKey(sess.ObjectKey, i+1) {
			_ = store.Delete(ctx, sess.Bucket, key)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"RequestId": idgen.RequestID(), "Id": sess.ID, "Kind": sess.Kind, "Object": sess.ObjectKey,
		"Size": info.Size, "ETag": info.ETag, "Status": "Completed",
	})
}

// ---------------------------------------------------------------- public play info

// handlePlayInfo serves play information for a PlayAuth token (no access
// key required). Clients POST a playauth form field.
func (s *Server) handlePlayInfo(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	auth := r.FormValue("playauth")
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
	if s.cfg.MPS.CallbackSecret == "" || !webhook.Verify(s.cfg.MPS.CallbackSecret, r.Header.Get(webhook.HeaderTimestamp), body,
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
			writeError(w, r, openapi.InternalError("callback was not committed"))
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"RequestId": idgen.RequestID(), "Accepted": len(env.Events)})
}

// ---------------------------------------------------------------- internal: edge sync

// edgeNodeHeader names the calling edge node on the internal sync routes. It
// is optional: requests without it keep the single node behavior of the
// earlier API.
const edgeNodeHeader = "X-OpenVaaS-Node"

// validEdgeNode reports whether id is a legal node identity: at most 64
// characters from [A-Za-z0-9._-]. The same rule applies to the header and to
// a NodeId inside a usage record, so an unusable value never reaches a per
// node table.
func validEdgeNode(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// edgeNodeID returns the validated node id of the request, or "" when the
// request carries no node header.
func edgeNodeID(r *http.Request) (string, error) {
	node := r.Header.Get(edgeNodeHeader)
	if node == "" {
		return "", nil
	}
	if !validEdgeNode(node) {
		return "", openapi.InvalidParameter("%s must be 1-64 characters from [A-Za-z0-9._-]", edgeNodeHeader)
	}
	return node, nil
}

func (s *Server) handleEdgeDomains(w http.ResponseWriter, r *http.Request) {
	if err := s.requireInternalToken(r); err != nil {
		writeError(w, r, err)
		return
	}
	node, err := edgeNodeID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	// An unparsable version is ignored rather than rejected: that caller
	// simply gets the full body.
	clientVersion := int64(0)
	if v, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64); err == nil {
		clientVersion = v
	}
	domains, version, err := s.svc.EdgeDomains(r.Context(), clientVersion, node != "")
	if errors.Is(err, errEdgeNotModified) {
		// The node already holds this configuration: an empty 304 saves the
		// body and the parse on every poll.
		w.WriteHeader(http.StatusNotModified)
		return
	}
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
	node, err := edgeNodeID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	tasks, maxID, err := s.svc.EdgeTasks(r.Context(), since, limit, node)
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
	node, err := edgeNodeID(r)
	if err != nil {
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
	if err := s.svc.AckEdgeTasks(r.Context(), in.Ids, node); err != nil {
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
	node, err := edgeNodeID(r)
	if err != nil {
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
	for i := range in.Usage {
		if in.Usage[i].NodeID == "" {
			in.Usage[i].NodeID = node // the header identifies records that omit NodeId
		} else if !validEdgeNode(in.Usage[i].NodeID) {
			writeError(w, r, openapi.InvalidParameter("usage NodeId must be 1-64 characters from [A-Za-z0-9._-]"))
			return
		}
	}
	if err := s.svc.ReportEdgeUsage(r.Context(), in.Usage); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"Accepted": len(in.Usage)})
}
