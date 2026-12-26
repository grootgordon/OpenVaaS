package edge

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// manager is the Go process around the OpenResty data plane: it renders
// nginx.conf, runs OpenResty as a supervised child, keeps the control
// plane loops (domains, tasks, usage) and pushes state into the data
// plane over the admin unix socket (03-SPEC-MANAGER.md).
type manager struct {
	cfg    Config
	logger *slog.Logger
	bin    string
	runDir string

	cp    *controlClient
	admin *adminClient
	usage *usageTracker
	state stateFiles
	gen   *generations

	domains  atomic.Pointer[domainTable]
	lastTask atomic.Int64

	// dirtyDomains and dirtyGens mark state the data plane has not
	// confirmed yet: set when new state is stored, cleared after a
	// successful push. Guarded by dirtyMu.
	dirtyMu      sync.Mutex
	dirtyDomains bool
	dirtyGens    bool

	// taskType of the most recent executed task, a hint for the data
	// plane tasks metric. Guarded by taskMu.
	taskMu     sync.Mutex
	taskType   string
	lastUsage  map[string]UsageRecord
	usageMu    sync.Mutex
	proc       *process
	procMu     sync.Mutex
	closing    atomic.Bool
	closeMu    sync.Mutex
	cancelRun  context.CancelFunc
	runDone    chan struct{}
	bgCancel   context.CancelFunc
	bgWG       sync.WaitGroup
	bgStarted  bool
	closeOnce  sync.Once
	sizeKick   chan struct{}
	restyVer   string
	runningErr error
}

// stateFiles are the paths of the persisted state inside the runtime
// directory (manager spec 4).
type stateFiles struct {
	runDir string
}

func (f stateFiles) domainsPath() string { return filepath.Join(f.runDir, "domains.json") }
func (f stateFiles) statePath() string   { return filepath.Join(f.runDir, "state.json") }
func (f stateFiles) usagePath() string   { return filepath.Join(f.runDir, "usage.json") }

// newManager builds the manager: it resolves and verifies the OpenResty
// binary, creates the runtime directory, extracts the embedded assets
// and renders nginx.conf. It fails only for configuration errors and a
// missing binary; the control plane may be down.
func newManager(cfg Config, logger *slog.Logger) (*manager, error) {
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	bin, err := lookupOpenResty(cfg)
	if err != nil {
		return nil, err
	}
	restyVer, err := verifyBinary(bin)
	if err != nil {
		return nil, err
	}
	// The rendered configuration must not depend on the working
	// directory: make every path absolute.
	cacheDir, err := filepath.Abs(cfg.Cache.Dir)
	if err != nil {
		return nil, err
	}
	cfg.Cache.Dir = cacheDir
	runDir := filepath.Dir(cacheDir) + string(filepath.Separator) + "run"
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return nil, fmt.Errorf("edge: create runtime dir: %w", err)
	}
	// nginx opens <prefix>/logs/error.log before it reads the
	// configured error_log, so the directory must exist.
	if err := os.MkdirAll(filepath.Join(runDir, "logs"), 0o700); err != nil {
		return nil, fmt.Errorf("edge: create runtime logs dir: %w", err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, fmt.Errorf("edge: create cache dir: %w", err)
	}
	if err := migrateStateFiles(cacheDir, runDir); err != nil {
		return nil, err
	}
	luaPath, err := extractAssets(runDir)
	if err != nil {
		return nil, err
	}
	conf, err := renderConfig(cfg, runDir, luaPath, restyVer)
	if err != nil {
		return nil, err
	}
	confPath := filepath.Join(runDir, "nginx.conf")
	if err := os.WriteFile(confPath, conf, 0o600); err != nil {
		return nil, fmt.Errorf("edge: write nginx.conf: %w", err)
	}
	st := readStateFile(filepath.Join(runDir, "state.json"))
	m := &manager{
		cfg:       cfg,
		logger:    logger,
		bin:       bin,
		runDir:    runDir,
		cp:        newControlClient(cfg.ControlPlane.Endpoint, cfg.ControlPlane.InternalToken),
		admin:     newAdminClient(filepath.Join(runDir, "admin.sock")),
		usage:     newUsageTracker(filepath.Join(runDir, "usage.json")),
		state:     stateFiles{runDir: runDir},
		gen:       newGenerations(st.Generations),
		lastUsage: map[string]UsageRecord{},
		sizeKick:  make(chan struct{}, 1),
		restyVer:  restyVer,
	}
	m.cp.node = cfg.NodeID
	m.lastTask.Store(st.LastTaskId)
	m.domains.Store(compileTable(readDomainsFile(m.state.domainsPath())))
	return m, nil
}

// migrateStateFiles keeps the persisted state of existing installations:
// domains.json, state.json and usage.json of the old cache directory are
// copied (never moved) into the runtime directory when they are not
// there yet.
func migrateStateFiles(cacheDir, runDir string) error {
	for _, name := range []string{"domains.json", "state.json", "usage.json"} {
		dst := filepath.Join(runDir, name)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		src, err := os.ReadFile(filepath.Join(cacheDir, name))
		if err != nil {
			continue
		}
		if err := writeFileAtomic(dst, src, 0o600); err != nil {
			return fmt.Errorf("edge: migrate %s: %w", name, err)
		}
	}
	return nil
}

func (m *manager) Addr() string { return strings.TrimSpace(m.cfg.Server.Listen) }

// render writes nginx.conf from the embedded template.
func (m *manager) render() error {
	luaPath, err := extractAssets(m.runDir)
	if err != nil {
		return err
	}
	conf, err := renderConfig(m.cfg, m.runDir, luaPath, m.restyVer)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(m.runDir, "nginx.conf"), conf, 0o600); err != nil {
		return fmt.Errorf("edge: write nginx.conf: %w", err)
	}
	return nil
}

// startProc starts OpenResty and waits until the admin socket answers
// (deadline 30 s). A child that exits earlier fails the start with the
// tail of error.log.
func (m *manager) startProc(ctx context.Context) error {
	// A child that died hard (SIGKILL, crash) leaves its unix sockets
	// on disk; nginx would fail to bind them again. The manager is the
	// single owner of the runtime directory, so leftovers are removed.
	for _, name := range []string{"admin.sock", "origin.sock"} {
		p := filepath.Join(m.runDir, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode()&os.ModeSocket != 0 {
			_ = os.Remove(p)
		}
	}
	p, err := startProcess(m.bin, m.runDir, m.logger)
	if err != nil {
		return err
	}
	m.procMu.Lock()
	m.proc = p
	m.procMu.Unlock()
	deadline := time.Now().Add(30 * time.Second)
	for {
		st, serr := m.admin.state(ctx)
		if serr == nil {
			// OpenResty starts its usage counters at zero: drop the
			// baseline of the previous poll so the first poll after
			// this start adds every series in full.
			m.resetUsageBaseline()
			m.logger.Info("edge: openresty ready", "version", st.OpenResty, "state_version", st.StateVersion, "domains", st.Domains)
			return nil
		}
		select {
		case <-p.exited:
			return fmt.Errorf("edge: openresty exited during start: %v; error log tail: %s", p.exitErr, errorTail(m.runDir))
		default:
		}
		if ctx.Err() != nil {
			p.stop()
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			p.stop()
			return fmt.Errorf("edge: openresty did not become ready within 30s (last admin error: %v); error log tail: %s", serr, errorTail(m.runDir))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// markDomainsDirty and markGensDirty record state the data plane has
// not confirmed yet; the flags are cleared by the successful push.
func (m *manager) markDomainsDirty() {
	m.dirtyMu.Lock()
	m.dirtyDomains = true
	m.dirtyMu.Unlock()
}

func (m *manager) markGensDirty() {
	m.dirtyMu.Lock()
	m.dirtyGens = true
	m.dirtyMu.Unlock()
}

func (m *manager) domainsDirty() bool {
	m.dirtyMu.Lock()
	defer m.dirtyMu.Unlock()
	return m.dirtyDomains
}

func (m *manager) gensDirty() bool {
	m.dirtyMu.Lock()
	defer m.dirtyMu.Unlock()
	return m.dirtyGens
}

// pushDomains uploads the persisted domains. A failure marks the state
// dirty, so a later SyncOnce retries the push even when the control
// plane meanwhile answers 304.
func (m *manager) pushDomains(ctx context.Context) error {
	resp := readDomainsFile(m.state.domainsPath())
	if err := m.admin.putDomains(ctx, resp); err != nil {
		m.markDomainsDirty()
		return fmt.Errorf("edge: push domains: %w", err)
	}
	m.dirtyMu.Lock()
	m.dirtyDomains = false
	m.dirtyMu.Unlock()
	return nil
}

// pushGenerations uploads the purge generations, with the same dirty
// handling as pushDomains.
func (m *manager) pushGenerations(ctx context.Context, taskType string) error {
	if err := m.admin.putGenerations(ctx, m.gen.snapshot(), taskType); err != nil {
		m.markGensDirty()
		return fmt.Errorf("edge: push generations: %w", err)
	}
	m.dirtyMu.Lock()
	m.dirtyGens = false
	m.dirtyMu.Unlock()
	return nil
}

// pushDirty retries every state kind the data plane has not confirmed.
func (m *manager) pushDirty(ctx context.Context) error {
	var first error
	if m.domainsDirty() {
		if err := m.pushDomains(ctx); err != nil && first == nil {
			first = err
		}
	}
	if m.gensDirty() {
		if err := m.pushGenerations(ctx, ""); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// pushState uploads the persisted domains and generations. It pushes
// both unconditionally (a restarted data plane starts empty) and
// clears the dirty flags when it succeeds.
func (m *manager) pushState() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	m.markDomainsDirty()
	m.markGensDirty()
	return m.pushDirty(ctx)
}

// Run starts the data plane and serves until ctx is done, then shuts
// down. Unexpected child exits restart OpenResty with a backoff; ten
// consecutive failed starts end Run with an error. A Close that races
// the start either cancels the registered context or, when it ran
// earlier, makes Run refuse to start at all.
func (m *manager) Run(ctx context.Context) error {
	m.closeMu.Lock()
	if m.closing.Load() {
		m.closeMu.Unlock()
		return errors.New("edge: manager is closed")
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.cancelRun = cancel
	done := make(chan struct{})
	m.runDone = done
	m.closeMu.Unlock()
	defer func() {
		cancel()
		close(done)
	}()

	if err := m.render(); err != nil {
		return err
	}
	if err := m.startProc(runCtx); err != nil {
		return err
	}
	// Close may have run the whole stop sequence while the child was
	// starting; do not bring up a data plane behind it.
	if runCtx.Err() != nil {
		m.shutdown()
		return nil
	}
	if err := m.pushState(); err != nil {
		m.stopProcess()
		return err
	}
	if runCtx.Err() != nil {
		m.shutdown()
		return nil
	}
	m.StartBackground(runCtx)

	var runErr error
	backoff := time.Second
	failures := 0
	for {
		m.procMu.Lock()
		p := m.proc
		m.procMu.Unlock()
		select {
		case <-runCtx.Done():
			m.shutdown()
			return runErr
		case <-p.exited:
			if m.closing.Load() {
				// The shutdown sequence owns this exit.
				m.shutdown()
				return runErr
			}
			m.logger.Error("edge: openresty exited unexpectedly", "error", p.exitErr)
			restarted := false
			for !restarted {
				failures++
				if failures >= 10 {
					err := fmt.Errorf("edge: openresty failed %d starts in a row: %v", failures, runErr)
					m.stopProcess()
					m.shutdown()
					return err
				}
				select {
				case <-runCtx.Done():
					m.shutdown()
					return runErr
				case <-time.After(backoff):
				}
				if backoff < 30*time.Second {
					backoff *= 2
				}
				if err := m.startProc(runCtx); err != nil {
					runErr = err
					m.logger.Error("edge: openresty restart failed", "error", err)
					continue
				}
				if err := m.pushState(); err != nil {
					m.logger.Warn("edge: push state after restart failed", "error", err)
				} else {
					// The restart wiped the data plane counters and
					// its cache size: measure and push again now.
					m.kickCacheSize()
				}
				m.logger.Info("edge: openresty restarted")
				failures = 0
				restarted = true
			}
		}
	}
}

// stopProcess stops the current child without touching the loops.
func (m *manager) stopProcess() {
	m.procMu.Lock()
	p := m.proc
	m.procMu.Unlock()
	if p != nil {
		p.stop()
	}
}

// shutdown runs the stop sequence of manager spec 5: flush the worker
// counters, collect the final usage, stop the loops, stop the child and
// report and persist usage. Both Run and Close call it; closeOnce lets
// exactly one of them do the work while the other returns.
func (m *manager) shutdown() {
	m.closeOnce.Do(func() {
		m.closing.Store(true)
		fctx, fcancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = m.admin.flush(fctx)
		fcancel()
		time.Sleep(1500 * time.Millisecond)
		// A fresh context: the final collection gets its full timeout
		// even when the flush used most of its own.
		uctx, ucancel := context.WithTimeout(context.Background(), 10*time.Second)
		m.collectUsage(uctx)
		ucancel()
		m.StopBackground()
		m.stopProcess()
		repCtx, repCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer repCancel()
		if err := m.reportUsage(repCtx); err != nil {
			m.logger.Warn("edge: usage report failed", "error", err)
		}
		if err := m.usage.save(time.Now()); err != nil {
			m.logger.Warn("edge: persist usage failed", "error", err)
		}
	})
}

// Close stops the manager: it cancels a running Run, stops the
// background loops and the child process and runs the final usage
// collection once. It is safe to call twice and concurrently with Run:
// closeOnce lets one caller run the stop sequence while the other waits
// for Run to return.
func (m *manager) Close() error {
	m.closing.Store(true)
	m.closeMu.Lock()
	cancel := m.cancelRun
	done := m.runDone
	m.closeMu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.shutdown()
	if done != nil {
		select {
		case <-done:
		case <-time.After(60 * time.Second):
			m.logger.Error("edge: manager shutdown timed out")
		}
	}
	return nil
}

// StartBackground launches the control plane sync, usage and cache
// size loops. The first sync runs immediately in the background so a
// control plane that is down at boot does not delay start-up. Run calls
// it itself; calling it before Run is harmless (the loops retry while
// the data plane is not up yet).
func (m *manager) StartBackground(ctx context.Context) {
	m.closeMu.Lock()
	defer m.closeMu.Unlock()
	if m.bgStarted {
		return
	}
	m.bgStarted = true
	bgCtx, cancel := context.WithCancel(ctx)
	m.bgCancel = cancel
	m.bgWG.Add(3)
	go func() {
		defer m.bgWG.Done()
		_ = m.SyncOnce(bgCtx)
		m.syncLoop(bgCtx)
	}()
	go func() {
		defer m.bgWG.Done()
		m.usageLoop(bgCtx)
	}()
	go func() {
		defer m.bgWG.Done()
		m.sizeLoop(bgCtx)
	}()
}

// StopBackground stops the background loops and waits for in-flight
// work.
func (m *manager) StopBackground() {
	m.closeMu.Lock()
	cancel := m.bgCancel
	m.bgStarted = false
	m.closeMu.Unlock()
	if cancel != nil {
		cancel()
		m.bgCancel = nil
	}
	m.bgWG.Wait()
}

func (m *manager) syncLoop(ctx context.Context) {
	t := time.NewTicker(m.cfg.ControlPlane.SyncInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = m.SyncOnce(ctx)
		}
	}
}

func (m *manager) usageLoop(ctx context.Context) {
	t := time.NewTicker(m.cfg.ControlPlane.UsageInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.collectUsage(ctx)
			if err := m.reportUsage(ctx); err != nil {
				m.logger.Warn("edge: usage report failed", "error", err)
			}
			if err := m.usage.save(time.Now()); err != nil {
				m.logger.Warn("edge: persist usage failed", "error", err)
			}
		}
	}
}

// kickCacheSize asks the size loop for an immediate walk (a restarted
// data plane lost its cache size). Never blocks.
func (m *manager) kickCacheSize() {
	select {
	case m.sizeKick <- struct{}{}:
	default:
	}
}

// sizeLoop measures the cache directory and pushes the byte count to
// the data plane, which has no file system API of its own. The first
// walk runs immediately (Run starts the loops only after the data
// plane is ready); the walk and the push run sequentially in this
// goroutine, so they never overlap themselves.
func (m *manager) sizeLoop(ctx context.Context) {
	t := time.NewTicker(m.cfg.Cache.SizeInterval)
	defer t.Stop()
	for {
		m.pushCacheSize(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.sizeKick:
		}
	}
}

// pushCacheSize walks the cache directory once and pushes the total
// size of the regular files it finds.
func (m *manager) pushCacheSize(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var total int64
	err := filepath.WalkDir(m.cfg.Cache.Dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		// A file that vanished during the walk contributes nothing.
		if info, ierr := d.Info(); ierr == nil {
			total += info.Size()
		}
		return ctx.Err()
	})
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		m.logger.Warn("edge: cache size walk failed", "error", err)
		return
	}
	if err := m.admin.putCacheBytes(ctx, total); err != nil {
		if st, ok := adminStatus(err); ok && st == http.StatusNotFound {
			// A data plane without the endpoint yet; not an error.
			m.logger.Debug("edge: cache size push not supported by the data plane", "error", err)
		} else {
			m.logger.Warn("edge: cache size push failed", "error", err)
		}
	}
}

// SyncOnce pulls the domain configuration, pushes it to the data plane
// when it changed and runs pending tasks. State the data plane has not
// confirmed yet (the dirty flags) is pushed on every run, including
// after a 304.
func (m *manager) SyncOnce(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	domErr := m.syncDomains(ctx)
	if domErr != nil && !errors.Is(domErr, errNotModifiedDom) {
		m.logger.Warn("edge: domain sync failed, keeping local configuration", "error", domErr)
	}
	if err := m.pushDirty(ctx); err != nil {
		m.logger.Warn("edge: push pending state to openresty failed", "error", err)
	}
	taskErr := m.syncTasks(ctx)
	if taskErr != nil {
		m.logger.Warn("edge: task sync failed", "error", taskErr)
	}
	if domErr != nil && !errors.Is(domErr, errNotModifiedDom) {
		return domErr
	}
	return taskErr
}

// ReportUsageOnce reports the pending usage counters.
func (m *manager) ReportUsageOnce(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := m.reportUsage(ctx); err != nil {
		m.logger.Warn("edge: usage report failed", "error", err)
		return err
	}
	return nil
}

// syncDomains pulls the domain configuration with the node identity and
// the last known version; a 304 keeps the current set. A changed
// configuration is persisted and pushed to the data plane; a failed
// push marks the state dirty so the next SyncOnce retries it even when
// the control plane then answers 304.
func (m *manager) syncDomains(ctx context.Context) error {
	q := url.Values{}
	if m.cp.node != "" {
		if t := m.domains.Load(); t != nil && t.version != 0 {
			q.Set("version", strconv.FormatInt(t.version, 10))
		}
	}
	var resp domainsResponse
	if err := m.cp.get(ctx, domainsPath, q, &resp); err != nil {
		return err
	}
	old := m.domains.Load()
	m.domains.Store(compileTable(resp))
	if err := writeDomainsFile(m.state.domainsPath(), resp); err != nil {
		m.logger.Warn("edge: persist domains failed", "error", err)
	}
	if old == nil || old.version != resp.Version {
		m.logger.Info("edge: domain configuration updated", "version", resp.Version, "domains", len(resp.Domains))
	}
	return m.pushDomains(ctx)
}

// syncTasks pulls, executes and acknowledges maintenance tasks. The
// generations are persisted and pushed before the acknowledgement; a
// failed push aborts the page without acking, so the cursor stays and
// the tasks are executed again on the next sync.
func (m *manager) syncTasks(ctx context.Context) error {
	return fetchTasks(ctx, m.cp, m.lastTask.Load(), m.executeTask,
		func() error {
			m.persistState()
			pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return m.pushGenerations(pctx, m.currentTaskType())
		},
		func(maxID int64) {
			m.lastTask.Store(maxID)
			m.persistState()
		})
}

func (m *manager) currentTaskType() string {
	m.taskMu.Lock()
	defer m.taskMu.Unlock()
	return m.taskType
}

// persistState writes state.json (cursor and generations).
func (m *manager) persistState() {
	st := edgeState{LastTaskId: m.lastTask.Load(), Generations: m.gen.snapshot()}
	if err := writeStateFile(m.state.statePath(), st); err != nil {
		m.logger.Warn("edge: persist task state failed", "error", err)
	}
}

// executeTask applies one task to the data plane: purges become
// generation bumps, preloads become admin calls. Failures are logged
// and the task is still acknowledged (tasks are idempotent).
func (m *manager) executeTask(ctx context.Context, t Task) {
	if t.ObjectPath == "" && !strings.EqualFold(t.Type, "Dir") {
		m.logger.Warn("edge: task without object path", "id", t.Id, "type", t.Type)
		return
	}
	typ := strings.ToLower(t.Type)
	m.taskMu.Lock()
	m.taskType = typ
	m.taskMu.Unlock()
	targets, all := taskTargets(m.domains.Load(), t)
	for _, d := range targets {
		if !d.enabled() || (t.TenantID != 0 && d.TenantId != t.TenantID) {
			continue
		}
		switch typ {
		case "refresh":
			m.gen.bump(d.name, t.ObjectPath)
		case "dir":
			m.gen.bump(d.name, t.ObjectPath)
		case "preload":
			if err := m.admin.preload(ctx, d.DomainName, t.ObjectPath); err != nil {
				m.logger.Warn("edge: preload skipped", "domain", d.name, "path", t.ObjectPath, "error", err)
			}
		default:
			m.logger.Warn("edge: unknown task type", "id", t.Id, "type", t.Type)
			return
		}
	}
	if len(targets) == 0 && !all {
		m.logger.Warn("edge: task for unknown domain", "id", t.Id, "domain", t.DomainName)
	}
}

// usageDeltaKey identifies one cumulative counter series.
func usageDeltaKey(r UsageRecord) string {
	return strconv.FormatInt(r.TenantID, 10) + "|" + r.DomainName + "|" + strconv.FormatInt(r.HourTs, 10)
}

// resetUsageBaseline drops the baseline of the previous /usage poll.
// Every successful OpenResty start resets its counters to zero, so the
// first poll after a start must add each series in full; startProc
// calls this when the data plane becomes ready (and after every
// supervised restart).
func (m *manager) resetUsageBaseline() {
	m.usageMu.Lock()
	m.lastUsage = nil
	m.usageMu.Unlock()
}

// collectUsage polls the data plane counters and adds the delta since
// the previous poll to the usage tracker. A counter that went backwards
// means OpenResty restarted without the manager seeing the start: the
// baseline is reset and nothing is added. The new baseline is built
// locally and swapped in once, so concurrent polls cannot race on it.
func (m *manager) collectUsage(ctx context.Context) {
	recs, err := m.admin.usage(ctx)
	if err != nil {
		m.logger.Warn("edge: usage collect failed", "error", err)
		return
	}
	cur := make(map[string]UsageRecord, len(recs))
	for _, r := range recs {
		cur[usageDeltaKey(r)] = r
	}
	m.usageMu.Lock()
	prev := m.lastUsage
	m.lastUsage = cur
	m.usageMu.Unlock()
	for _, r := range recs {
		if r.DomainName == "" {
			continue
		}
		p, ok := prev[usageDeltaKey(r)]
		if !ok {
			// First poll of this series: everything so far is unreported.
			m.usage.addDelta(r.TenantID, r.DomainName, r.HourTs, r.Requests, r.TrafficBytes, r.HitBytes)
			continue
		}
		if r.Requests < p.Requests || r.TrafficBytes < p.TrafficBytes || r.HitBytes < p.HitBytes {
			continue // OpenResty restarted: baseline only
		}
		m.usage.addDelta(r.TenantID, r.DomainName, r.HourTs,
			r.Requests-p.Requests, r.TrafficBytes-p.TrafficBytes, r.HitBytes-p.HitBytes)
	}
}

// reportUsage sends every bucket that changed since the last successful
// report, stamped with the node identity. The stamps are applied to
// copies: markReported compares the stored records, and stamped copies
// would never compare equal (NodeId), leaving every bucket dirty and
// re-reported on every interval.
func (m *manager) reportUsage(ctx context.Context) error {
	recs := m.usage.pending()
	if len(recs) == 0 {
		return nil
	}
	stamped := recs
	if m.cfg.NodeID != "" {
		stamped = make([]UsageRecord, len(recs))
		for i := range recs {
			stamped[i] = recs[i]
			stamped[i].NodeID = m.cfg.NodeID
		}
	}
	if err := m.cp.post(ctx, usagePath, usageRequest{Usage: stamped}); err != nil {
		return err
	}
	m.usage.markReported(recs)
	return nil
}
