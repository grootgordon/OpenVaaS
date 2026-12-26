package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/httpx"
)

const (
	domainsPath  = "/internal/edge/domains"
	tasksPath    = "/internal/edge/tasks"
	tasksAckPath = "/internal/edge/tasks/ack"
	usagePath    = "/internal/edge/usage"
	taskPageSize = 100
	// maxTaskPages bounds how many task pages are drained per sync.
	maxTaskPages = 100
)

// Task is one maintenance task pulled from the control plane.
type Task struct {
	TenantID   int64  `json:"TenantId,omitempty"`
	Id         int64  `json:"Id"`
	Type       string `json:"Type"` // Refresh | Dir | Preload
	DomainName string `json:"DomainName"`
	ObjectPath string `json:"ObjectPath"`
}

type tasksResponse struct {
	Tasks []Task `json:"Tasks"`
	MaxId int64  `json:"MaxId"`
}

type ackRequest struct {
	Ids []int64 `json:"Ids"`
}

type usageRequest struct {
	Usage []UsageRecord `json:"Usage"`
}

// errNotModifiedDom means the control plane answered 304: the caller
// already holds the current domain configuration.
var errNotModifiedDom = errors.New("edge: domain configuration unchanged")

// controlClient talks to the VOD control plane internal API.
type controlClient struct {
	endpoint string
	token    string
	// node identifies this edge node to the control plane (the
	// X-OpenVaaS-Node header). Empty keeps the single node behavior.
	node string
	http *http.Client
}

func newControlClient(endpoint, token string) *controlClient {
	return &controlClient{
		endpoint: strings.TrimRight(endpoint, "/"),
		token:    token,
		http:     &http.Client{Timeout: 10 * time.Second, CheckRedirect: httpx.NoRedirect},
	}
}

func (c *controlClient) get(ctx context.Context, path string, query url.Values, out any) error {
	u := c.endpoint + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	return c.do(req, out)
}

func (c *controlClient) post(ctx context.Context, path string, in any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, nil)
}

func (c *controlClient) do(req *http.Request, out any) error {
	req.Header.Set("X-Internal-Token", c.token)
	if c.node != "" {
		req.Header.Set("X-OpenVaaS-Node", c.node)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return errNotModifiedDom
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("edge: control plane %s %s: status %d", req.Method, req.URL.Path, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("edge: control plane %s %s: %w", req.Method, req.URL.Path, err)
	}
	return nil
}

// edgeState is the small state file kept next to the cache. Generations
// holds the purge generation per domain and path node; empty paths mean
// the whole domain. It is written by both engines.
type edgeState struct {
	LastTaskId  int64                        `json:"last_task_id"`
	Generations map[string]map[string]uint64 `json:"generations,omitempty"`
}

// readStateFile loads a persisted state file; a missing or damaged file
// yields the zero state.
func readStateFile(path string) edgeState {
	var st edgeState
	raw, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return edgeState{}
	}
	return st
}

// writeStateFile persists a state file atomically with 0600.
func writeStateFile(path string, st edgeState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, raw, 0o600)
}

// readDomainsFile loads a persisted domains.json; a missing or damaged
// file yields an empty response.
func readDomainsFile(path string) domainsResponse {
	var resp domainsResponse
	raw, err := os.ReadFile(path)
	if err != nil {
		return resp
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return domainsResponse{}
	}
	return resp
}

// writeDomainsFile persists a domains.json atomically with 0600.
func writeDomainsFile(path string, resp domainsResponse) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, raw, 0o600)
}

func (s *Server) loadState() {
	st := readStateFile(s.statePath)
	s.lastTaskID.Store(st.LastTaskId)
}

func (s *Server) saveState() {
	st := edgeState{LastTaskId: s.lastTaskID.Load()}
	if err := writeStateFile(s.statePath, st); err != nil {
		s.logger.Warn("edge: persist task state failed", "error", err)
	}
}

func (s *Server) domainsFile() string { return filepath.Join(s.cfg.Cache.Dir, "domains.json") }

// persistDomains stores the last known good configuration so the edge
// can serve after a restart while the control plane is unreachable.
func (s *Server) persistDomains(resp domainsResponse) {
	if err := writeDomainsFile(s.domainsFile(), resp); err != nil {
		s.logger.Warn("edge: persist domains failed", "error", err)
	}
}

func (s *Server) loadPersistedDomains() {
	raw, err := os.ReadFile(s.domainsFile())
	if err != nil {
		return
	}
	var resp domainsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return
	}
	s.domains.Store(compileTable(resp))
}

// syncDomains pulls the domain configuration and replaces the current
// set. The previous set is kept when the control plane fails.
func (s *Server) syncDomains(ctx context.Context) error {
	var resp domainsResponse
	if err := s.cp.get(ctx, domainsPath, nil, &resp); err != nil {
		return err
	}
	old := s.domains.Load()
	s.domains.Store(compileTable(resp))
	s.persistDomains(resp)
	if old == nil || old.version != resp.Version {
		s.logger.Info("edge: domain configuration updated", "version", resp.Version, "domains", len(resp.Domains))
	}
	return nil
}

// fetchTasks pages through the pending tasks of the control plane. For
// every page it executes the new tasks, calls beforeAck (so effects can
// be persisted and pushed before the acknowledgement; an error aborts
// the page without acking, so the cursor stays and the tasks are
// executed again on the next sync), posts the acknowledgement and
// finally calls commit with the highest task id of the page (the cursor
// only advances after a successful ack).
func fetchTasks(ctx context.Context, cp *controlClient, since int64, exec func(context.Context, Task), beforeAck func() error, commit func(maxID int64)) error {
	for page := 0; page < maxTaskPages; page++ {
		q := url.Values{}
		q.Set("since", fmt.Sprint(since))
		q.Set("limit", fmt.Sprint(taskPageSize))
		var resp tasksResponse
		if err := cp.get(ctx, tasksPath, q, &resp); err != nil {
			return err
		}
		if len(resp.Tasks) == 0 {
			return nil
		}
		ids := make([]int64, 0, len(resp.Tasks))
		var maxID int64
		for _, t := range resp.Tasks {
			if t.Id <= since {
				continue // already executed
			}
			exec(ctx, t)
			ids = append(ids, t.Id)
			if t.Id > maxID {
				maxID = t.Id
			}
		}
		if len(ids) == 0 {
			return nil
		}
		if beforeAck != nil {
			if err := beforeAck(); err != nil {
				return err
			}
		}
		if err := cp.post(ctx, tasksAckPath, ackRequest{Ids: ids}); err != nil {
			return err
		}
		if commit != nil {
			commit(maxID)
		}
		since = maxID
		if len(resp.Tasks) < taskPageSize {
			return nil
		}
	}
	return nil
}

// syncTasks pulls, executes and acknowledges maintenance tasks.
func (s *Server) syncTasks(ctx context.Context) error {
	return fetchTasks(ctx, s.cp, s.lastTaskID.Load(), s.executeTask, nil, func(maxID int64) {
		s.lastTaskID.Store(maxID)
		s.saveState()
	})
}

// taskTargets selects the domains a task applies to: every domain for
// the "*" target, otherwise the one named domain. The caller applies the
// enabled and tenant filters.
func taskTargets(table *domainTable, t Task) ([]*domain, bool) {
	all := t.DomainName == "*"
	if all {
		return table.list, true
	}
	if d := table.byName[strings.ToLower(t.DomainName)]; d != nil {
		return []*domain{d}, false
	}
	return nil, false
}

// executeTask runs one task. Failures are logged and the task is still
// acknowledged: tasks are idempotent and must not block the queue.
func (s *Server) executeTask(ctx context.Context, t Task) {
	if t.ObjectPath == "" && !strings.EqualFold(t.Type, "Dir") {
		s.logger.Warn("edge: task without object path", "id", t.Id, "type", t.Type)
		return
	}
	targets, all := taskTargets(s.domains.Load(), t)
	for _, d := range targets {
		if !d.enabled() || (t.TenantID != 0 && d.TenantId != t.TenantID) {
			continue
		}
		switch strings.ToLower(t.Type) {
		case "refresh":
			s.cache.purgePath(d.name, t.ObjectPath)
		case "dir":
			if t.ObjectPath == "" {
				s.cache.purgeDomain(d.name)
			} else {
				s.cache.purgePrefix(d.name, t.ObjectPath)
			}
		case "preload":
			s.preload(ctx, d, t.ObjectPath)
		default:
			s.logger.Warn("edge: unknown task type", "id", t.Id, "type", t.Type)
			return
		}
	}
	if len(targets) == 0 && !all {
		s.logger.Warn("edge: task for unknown domain", "id", t.Id, "domain", t.DomainName)
	}
	s.metrics.Inc("openvaas_edge_tasks_total", "Maintenance tasks executed", 1, "type", strings.ToLower(t.Type))
}

// preload fetches an object into the cache; errors are ignored.
func (s *Server) preload(ctx context.Context, d *domain, urlPath string) {
	ttl := time.Duration(d.ttl(urlPath, s.cfg.Cache.DefaultTTL)) * time.Second
	if ttl <= 0 {
		return
	}
	ck := d.cacheKey(urlPath)
	if _, state := s.cache.lookup(ck.key(), s.now()); state == cacheFresh {
		return
	}
	_, release, err := s.obtain(ctx, d, ck, ttl, "")
	release()
	if err != nil && !errors.Is(err, errTooLarge) {
		s.logger.Debug("edge: preload skipped", "domain", d.name, "path", urlPath, "error", err)
	}
}

// reportUsage sends every bucket that changed since the last successful
// report.
func (s *Server) reportUsage(ctx context.Context) error {
	recs := s.usage.pending()
	if len(recs) == 0 {
		return nil
	}
	if err := s.cp.post(ctx, usagePath, usageRequest{Usage: recs}); err != nil {
		return err
	}
	s.usage.markReported(recs)
	return nil
}

// SyncOnce pulls the domain configuration and runs pending tasks.
func (s *Server) SyncOnce(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	domErr := s.syncDomains(ctx)
	if domErr != nil {
		s.logger.Warn("edge: domain sync failed, keeping local configuration", "error", domErr)
	}
	taskErr := s.syncTasks(ctx)
	if taskErr != nil {
		s.logger.Warn("edge: task sync failed", "error", taskErr)
	}
	if domErr != nil {
		return domErr
	}
	return taskErr
}

// ReportUsageOnce reports the pending usage counters.
func (s *Server) ReportUsageOnce(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.reportUsage(ctx); err != nil {
		s.logger.Warn("edge: usage report failed", "error", err)
		return err
	}
	return nil
}

func (s *Server) syncLoop(ctx context.Context) {
	t := time.NewTicker(s.cfg.ControlPlane.SyncInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = s.SyncOnce(ctx)
		}
	}
}

func (s *Server) usageLoop(ctx context.Context) {
	t := time.NewTicker(s.cfg.ControlPlane.UsageInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = s.ReportUsageOnce(ctx)
			if err := s.usage.save(s.now()); err != nil {
				s.logger.Warn("edge: persist usage failed", "error", err)
			}
		}
	}
}
