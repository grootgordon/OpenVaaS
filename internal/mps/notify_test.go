package mps

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// submitMediaInfo submits a media information job and returns its id.
func (e *testEnv) submitMediaInfo(t *testing.T, object string, extra map[string]any) string {
	t.Helper()
	params := map[string]any{"Input": map[string]any{"Bucket": e.bucket, "Object": object}}
	for k, v := range extra {
		params[k] = v
	}
	out := e.do(t, e.client, "SubmitMediaInfoJob", params)
	return out["Job"].(map[string]any)["JobId"].(string)
}

// callbackRecorder is a webhook receiver that records the events it gets.
// A recorder with a gate holds every request open until the gate is closed;
// a recorder with a delay answers that much later.
type callbackRecorder struct {
	mu     sync.Mutex
	events []map[string]any
	status int
	delay  time.Duration
	gate   chan struct{}
}

func (r *callbackRecorder) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(req.Body).Decode(&payload)
		if r.gate != nil {
			<-r.gate
		} else if r.delay > 0 {
			time.Sleep(r.delay)
		}
		r.mu.Lock()
		if events, _ := payload["Events"].([]any); len(events) > 0 {
			r.events = append(r.events, events[0].(map[string]any))
		}
		r.mu.Unlock()
		status := r.status
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (r *callbackRecorder) waitFor(t *testing.T, jobID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		for _, e := range r.events {
			if e["JobId"] == jobID {
				r.mu.Unlock()
				return e
			}
		}
		r.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no callback for job %s", jobID)
	return nil
}

func (r *callbackRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

// notifyPipeline creates a pipeline whose webhook points at the recorder.
func (e *testEnv) notifyPipeline(t *testing.T, name string, rec *callbackRecorder) string {
	t.Helper()
	srv := rec.server(t)
	out := e.do(t, e.client, "AddPipeline", map[string]any{
		"Name": name,
		"NotifyConfig": map[string]any{
			"Type": "Webhook", "URL": srv.URL, "Secret": "s",
			"Events": []string{"MediaInfoComplete", "TranscodeComplete"},
		},
	})
	return out["Pipeline"].(map[string]any)["PipelineId"].(string)
}

// TestCancelNotifications: a job canceled while waiting and a job whose
// worker vanished after a cancel request both get their terminal callback
// (DESIGN-PLATFORM.md 9.1).
func TestCancelNotifications(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) {
		c.Worker.Enabled = false // nothing runs: jobs wait, and leases expire
		c.Worker.LeaseDuration = 300 * time.Millisecond
		c.Callback.Interval = 50 * time.Millisecond
	})
	e.uploadSample(t, "input/sample.mp4")
	rec := &callbackRecorder{}
	pipeID := e.notifyPipeline(t, "cancel", rec)

	// (1) Canceled while waiting.
	waiting := e.submitMediaInfo(t, "input/sample.mp4", map[string]any{"PipelineId": pipeID})
	e.do(t, e.client, "CancelJob", map[string]any{"JobId": waiting})
	if ev := rec.waitFor(t, waiting); ev["State"] != StateCanceled {
		t.Errorf("waiting job callback = %v", ev)
	}

	// (2) Claimed by a worker that then vanished, after a cancel request.
	running := e.submitMediaInfo(t, "input/sample.mp4", map[string]any{"PipelineId": pipeID})
	if _, err := e.srv.store.ClaimJobByID(t.Context(), running, "ghost-worker", 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	e.do(t, e.client, "CancelJob", map[string]any{"JobId": running})
	if ev := rec.waitFor(t, running); ev["State"] != StateCanceled {
		t.Errorf("reaped job callback = %v", ev)
	}
	if s := e.jobState(t, running)["State"]; s != StateCanceled {
		t.Errorf("reaped job state = %v", s)
	}
}

// TestIdempotencyRace: concurrent submissions with the same
// ClientRequestId all return the first job (G-42).
func TestIdempotencyRace(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")

	const n = 8
	var wg sync.WaitGroup
	ids := make([]string, n)
	errs := make([]error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			out, err := e.client.Do(t.Context(), "SubmitMediaInfoJob", map[string]any{
				"Input":           map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
				"ClientRequestId": "same-key",
			})
			if err != nil {
				errs[i] = err
				return
			}
			ids[i] = out["Job"].(map[string]any)["JobId"].(string)
		}(i)
	}
	close(start)
	wg.Wait()
	for i := range ids {
		if errs[i] != nil {
			t.Fatalf("request %d: %v", i, errs[i])
		}
		if ids[i] == "" || ids[i] != ids[0] {
			t.Errorf("request %d returned job %q, want %q", i, ids[i], ids[0])
		}
	}
}

// TestNotificationDeliveryIsConcurrent: a slow callback does not hold up
// the others (DESIGN-PLATFORM.md 9.1).
func TestNotificationDeliveryIsConcurrent(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) { c.Callback.Interval = 50 * time.Millisecond })
	e.uploadSample(t, "input/sample.mp4")
	// The slow receiver answers only when the test releases it. A fixed
	// delay made this test depend on the machine's load: on a busy machine
	// the fast callback arrived after the slow one had already answered.
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release) // before the receivers' Close, which waits for the request
	slow, fast := &callbackRecorder{gate: gate}, &callbackRecorder{}
	slowPipe := e.notifyPipeline(t, "slow", slow)
	fastPipe := e.notifyPipeline(t, "fast", fast)

	slowJob := e.submitMediaInfo(t, "input/sample.mp4", map[string]any{"PipelineId": slowPipe})
	fastJob := e.submitMediaInfo(t, "input/sample.mp4", map[string]any{"PipelineId": fastPipe})
	e.waitJob(t, e.client, slowJob)
	e.waitJob(t, e.client, fastJob)

	// The fast callback arrives while the slow one is still unanswered.
	fast.waitFor(t, fastJob)
	if slow.count() != 0 {
		t.Error("the slow callback already completed")
	}
	release()
	slow.waitFor(t, slowJob)
}

// TestListAndResendNotifications: a failed delivery can be found and sent
// again (DESIGN-PLATFORM.md 9.1).
func TestListAndResendNotifications(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) {
		c.Callback.Interval = 50 * time.Millisecond
		c.Callback.MaxAttempts = 1
	})
	e.uploadSample(t, "input/sample.mp4")
	rec := &callbackRecorder{status: http.StatusInternalServerError}
	pipeID := e.notifyPipeline(t, "flaky", rec)
	jobID := e.submitMediaInfo(t, "input/sample.mp4", map[string]any{"PipelineId": pipeID})
	e.waitJob(t, e.client, jobID)

	// The single attempt failed.
	deadline := time.Now().Add(15 * time.Second)
	var id string
	for time.Now().Before(deadline) {
		out := e.do(t, e.client, "ListNotifications", map[string]any{"JobId": jobID, "Status": "Failed"})
		list := out["NotificationList"].([]any)
		if len(list) == 1 {
			n := list[0].(map[string]any)
			id = n["NotificationId"].(string)
			if n["LastError"] == "" {
				t.Errorf("failed notification without an error: %v", n)
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if id == "" {
		t.Fatal("no failed notification record")
	}

	// Another tenant sees nothing.
	other, _ := e.newTenant(t, "other")
	if got := e.do(t, other, "ListNotifications", nil)["Total"].(float64); got != 0 {
		t.Errorf("another tenant sees %v notifications", got)
	}

	// The receiver recovers; resending delivers.
	rec.status = http.StatusOK
	var delivered atomic.Bool
	go func() {
		rec.waitFor(t, jobID)
		delivered.Store(true)
	}()
	e.do(t, e.client, "ResendNotification", map[string]any{"NotificationId": id})
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && !delivered.Load() {
		time.Sleep(50 * time.Millisecond)
	}
	if !delivered.Load() {
		t.Fatal("the notification was not delivered again")
	}
	if err := e.doErr(t, e.client, "ResendNotification", map[string]any{"NotificationId": "999999"}); !openapi.IsCode(err, "InvalidNotificationId.NotFound") {
		t.Errorf("resending an unknown notification = %v", err)
	}
}
