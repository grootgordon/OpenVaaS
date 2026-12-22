// Package audit records every OpenAPI call as an operation log entry and
// serves the DescribeOperationLogs action (DESIGN-PLATFORM.md 4.2). The
// gateway hands records to a Logger, which writes them in batches in the
// background so that logging never slows a request down.
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// Entry is one operation log record.
type Entry struct {
	ID          int64     `json:"-"`
	TenantID    int64     `json:"UserId"`
	AccessKeyID string    `json:"AccessKeyId"`
	Role        string    `json:"Role"`
	Action      string    `json:"Action"`
	RequestID   string    `json:"RequestId"`
	ClientIP    string    `json:"ClientIp"`
	Status      int       `json:"Status"`
	Code        string    `json:"Code,omitempty"`
	DurationMs  int64     `json:"DurationMs"`
	Params      string    `json:"Params,omitempty"`
	CreatedAt   time.Time `json:"CreateTime"`
}

// Sink stores entries.
type Sink interface {
	Write(ctx context.Context, entries []Entry) error
}

// ---------------------------------------------------------------- parameters

// maxParamValue is how much of a parameter value is kept.
const maxParamValue = 200

// sensitive marks parameters whose values must never be logged: anything
// that looks like a credential.
func sensitive(name, value string) bool {
	n := strings.ToLower(name)
	for _, word := range []string{"secret", "password", "signature", "token", "cipher", "key", "auth", "url", "functions", "originaddress", "objectpath", "userdata", "notifyconfig"} {
		if strings.Contains(n, word) {
			return true
		}
	}
	// A JSON blob can carry a credential under any name.
	v := strings.ToLower(value)
	for _, word := range []string{"secret", "password", "\"key\"", "token", "cipher", "signature", "auth_key", "https://", "http://"} {
		if strings.Contains(v, word) {
			return true
		}
	}
	return false
}

// SummarizeParams renders the parameters of a call as a compact JSON object:
// common protocol parameters and signatures are dropped, credential-like
// values are masked, long values are cut.
func SummarizeParams(params url.Values) string {
	out := make(map[string]string, len(params))
	for name, values := range params {
		if openapi.IsCommonParam(name) {
			continue
		}
		value := strings.Join(values, ",")
		if sensitive(name, value) {
			out[name] = "***"
			continue
		}
		if len(value) > maxParamValue {
			value = value[:maxParamValue] + "..."
		}
		out[name] = value
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	return string(raw)
}

// ---------------------------------------------------------------- logger

// Logger writes entries in batches in the background.
type Logger struct {
	sink     Sink
	ch       chan Entry
	interval time.Duration
	batch    int
	logger   *slog.Logger
	dropped  atomic.Int64
	wg       sync.WaitGroup
}

// NewLogger creates a logger with a buffer of `buffer` entries. A full
// buffer drops new entries (and counts them) rather than blocking a
// request.
func NewLogger(sink Sink, buffer int, interval time.Duration, batch int, logger *slog.Logger) *Logger {
	if buffer <= 0 {
		buffer = 4096
	}
	if interval <= 0 {
		interval = time.Second
	}
	if batch <= 0 {
		batch = 200
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Logger{sink: sink, ch: make(chan Entry, buffer), interval: interval, batch: batch, logger: logger}
}

// Record converts a gateway record and queues it. It never blocks.
func (l *Logger) Record(rec openapi.AuditRecord) {
	e := Entry{
		TenantID:    rec.TenantID,
		AccessKeyID: rec.AccessKeyID,
		Role:        string(rec.Role),
		Action:      rec.Action,
		RequestID:   rec.RequestID,
		ClientIP:    rec.ClientIP,
		Status:      rec.Status,
		Code:        rec.Code,
		DurationMs:  rec.Duration.Milliseconds(),
		Params:      SummarizeParams(rec.Params),
		CreatedAt:   rec.Time.UTC().Truncate(time.Second),
	}
	select {
	case l.ch <- e:
	default:
		if n := l.dropped.Add(1); n%1000 == 1 {
			l.logger.Warn("audit: buffer full, dropping operation log entries", "dropped", n)
		}
	}
}

// Start runs the writer in the background and returns immediately. Wait
// blocks until it has drained the buffer after its context was canceled.
func (l *Logger) Start(ctx context.Context) {
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		l.Run(ctx)
	}()
}

// Run writes queued entries until the context is canceled, then drains what
// is left. It blocks; callers that want a background writer use Start (or
// run Run in a goroutine they track themselves).
func (l *Logger) Run(ctx context.Context) {
	t := time.NewTicker(l.interval)
	defer t.Stop()
	batch := make([]Entry, 0, l.batch)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := l.sink.Write(context.WithoutCancel(ctx), batch); err != nil {
			l.logger.Error("audit: failed to write operation logs", "entries", len(batch), "error", err)
		}
		batch = batch[:0]
	}
	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case e := <-l.ch:
					batch = append(batch, e)
					if len(batch) >= l.batch {
						flush()
					}
				default:
					flush()
					return
				}
			}
		case e := <-l.ch:
			batch = append(batch, e)
			if len(batch) >= l.batch {
				flush()
			}
		case <-t.C:
			flush()
		}
	}
}

// Dropped returns how many entries were dropped because the buffer was
// full.
func (l *Logger) Dropped() int64 { return l.dropped.Load() }

// Wait blocks until a writer started with Start has returned (it drains
// the buffer first).
func (l *Logger) Wait() { l.wg.Wait() }

// ---------------------------------------------------------------- SQL sink

// SQLSink stores entries in a table named <prefix>operation_logs.
type SQLSink struct {
	db    *sql.DB
	table string
}

func NewSQLSink(d *sql.DB, prefix string) *SQLSink {
	return &SQLSink{db: d, table: prefix + "operation_logs"}
}

const entryCols = `tenant_id, access_key_id, role, action, request_id, client_ip, status, code, duration_ms, params, created_at`

func (s *SQLSink) Write(ctx context.Context, entries []Entry) error {
	if len(entries) == 0 {
		return nil
	}
	// One statement with several rows: fewer round trips, still plain SQL.
	rows := make([]string, 0, len(entries))
	args := make([]any, 0, len(entries)*11)
	for _, e := range entries {
		rows = append(rows, "(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
		args = append(args, e.TenantID, e.AccessKeyID, e.Role, e.Action, e.RequestID, e.ClientIP,
			e.Status, e.Code, e.DurationMs, e.Params, e.CreatedAt.UnixMilli())
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO `+s.table+`(`+entryCols+`) VALUES `+strings.Join(rows, ", "), args...)
	return err
}

// Filter selects operation log entries.
type Filter struct {
	TenantID  int64 // 0 means every tenant (root only)
	Action    string
	Succeeded bool
	Failed    bool // only calls that ended with an error code
	Start     time.Time
	End       time.Time
	PageNo    int
	PageSize  int
}

func (s *SQLSink) Query(ctx context.Context, f Filter) ([]Entry, int64, error) {
	where := "1 = 1"
	var args []any
	if f.TenantID > 0 {
		where += " AND tenant_id = ?"
		args = append(args, f.TenantID)
	}
	if f.Action != "" {
		where += " AND action = ?"
		args = append(args, f.Action)
	}
	if f.Succeeded {
		where += " AND code = ''"
	}
	if f.Failed {
		where += " AND code <> ''"
	}
	if !f.Start.IsZero() {
		where += " AND created_at >= ?"
		args = append(args, f.Start.UnixMilli())
	}
	if !f.End.IsZero() {
		where += " AND created_at <= ?"
		args = append(args, f.End.UnixMilli())
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM `+s.table+` WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.PageNo < 1 {
		f.PageNo = 1
	}
	if f.PageSize < 1 || f.PageSize > 100 {
		f.PageSize = 20
	}
	args = append(args, f.PageSize, (f.PageNo-1)*f.PageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT id, `+entryCols+` FROM `+s.table+` WHERE `+where+
		` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var created int64
		if err := rows.Scan(&e.ID, &e.TenantID, &e.AccessKeyID, &e.Role, &e.Action, &e.RequestID, &e.ClientIP,
			&e.Status, &e.Code, &e.DurationMs, &e.Params, &created); err != nil {
			return nil, 0, err
		}
		e.CreatedAt = db.Time(created).Truncate(time.Second)
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// DeleteBefore removes entries older than t and returns how many went.
func (s *SQLSink) DeleteBefore(ctx context.Context, t time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM `+s.table+` WHERE created_at < ?`, t.UnixMilli())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ---------------------------------------------------------------- action

type DescribeOperationLogsRequest struct {
	// Optional exact action name.
	ActionName string `json:"ActionName"`
	// Success, Fail or All.
	Status string `json:"Status"`
	// RFC3339, inclusive.
	StartTime string `json:"StartTime"`
	// RFC3339, inclusive.
	EndTime  string `json:"EndTime"`
	PageNo   int64  `json:"PageNo"`
	PageSize int64  `json:"PageSize"`
}

type DescribeOperationLogsResponse struct {
	OperationLogs []Entry `json:"OperationLogs"`
	Total         int64   `json:"Total"`
	PageNo        int64   `json:"PageNo"`
	PageSize      int64   `json:"PageSize"`
}

// RegisterActions adds DescribeOperationLogs. Root can filter by UserId,
// with TenantId accepted for compatibility.
func RegisterActions(srv *openapi.Server, sink *SQLSink) {
	openapi.RegisterTyped(srv, srv.Version, "DescribeOperationLogs", openapi.AuthUser,
		"Queries the operation logs: time, user, access key, action, source IP, request id, status, error code, duration and a summary of the parameters (credentials are masked).",
		func(ctx context.Context, req *openapi.Request, in *DescribeOperationLogsRequest) (*DescribeOperationLogsResponse, error) {
			// "Action" is a common parameter (the action being called), so
			// the filter has its own name.
			f := Filter{TenantID: req.TenantID(), Action: req.String("ActionName")}
			switch strings.ToLower(req.String("Status")) {
			case "", "all":
			case "fail":
				f.Failed = true
			case "success":
				f.Succeeded = true
			default:
				return nil, openapi.InvalidParameter("Status must be Success, Fail or All")
			}
			var err error
			if v := req.String("StartTime"); v != "" {
				if f.Start, err = time.Parse(time.RFC3339, v); err != nil {
					return nil, openapi.InvalidParameter("StartTime must be an RFC3339 timestamp")
				}
			}
			if v := req.String("EndTime"); v != "" {
				if f.End, err = time.Parse(time.RFC3339, v); err != nil {
					return nil, openapi.InvalidParameter("EndTime must be an RFC3339 timestamp")
				}
			}
			pageNo, err := req.Int64Default("PageNo", 1)
			if err != nil {
				return nil, err
			}
			pageSize, err := req.Int64Default("PageSize", 20)
			if err != nil {
				return nil, err
			}
			if pageNo < 1 || pageSize < 1 || pageSize > 100 {
				return nil, openapi.InvalidParameter("PageNo must be >= 1 and PageSize between 1 and 100")
			}
			f.PageNo, f.PageSize = int(pageNo), int(pageSize)
			entries, total, err := sink.Query(ctx, f)
			if err != nil {
				return nil, openapi.InternalError("failed to query operation logs: %v", err)
			}
			return &DescribeOperationLogsResponse{OperationLogs: entries, Total: total, PageNo: pageNo, PageSize: pageSize}, nil
		})
	srv.SetUserScope("DescribeOperationLogs", openapi.UserScopeAudit)
}
