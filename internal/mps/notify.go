package mps

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/secret"
	"github.com/grootgordon/OpenVaaS/pkg/webhook"
)

// Event is one job completion event delivered to a pipeline's webhook.
type Event struct {
	EventType      string                 `json:"EventType"`
	UserID         int64                  `json:"UserId"`
	JobID          string                 `json:"JobId"`
	JobType        string                 `json:"JobType"`
	State          string                 `json:"State"`
	Code           string                 `json:"Code,omitempty"`
	Message        string                 `json:"Message,omitempty"`
	Input          Input                  `json:"Input"`
	OutputBucket   string                 `json:"OutputBucket,omitempty"`
	OutputLocation string                 `json:"OutputLocation,omitempty"`
	Outputs        []Output               `json:"Outputs,omitempty"`
	Snapshots      []Snapshot             `json:"Snapshots,omitempty"`
	Sprite         *SpriteResult          `json:"Sprite,omitempty"`
	MediaInfo      *ffmpeg.MediaInfo      `json:"MediaInfo,omitempty"`
	Analysis       *ffmpeg.AnalysisResult `json:"Analysis,omitempty"`
	UserData       string                 `json:"UserData,omitempty"`
	CreateTime     time.Time              `json:"CreateTime"`
	StartTime      *time.Time             `json:"StartTime,omitempty"`
	FinishTime     *time.Time             `json:"FinishTime,omitempty"`
}

// EventEnvelope is the JSON body posted to a webhook.
type EventEnvelope struct {
	Events []Event `json:"Events"`
}

// Notifier turns finished jobs into signed webhook deliveries and retries
// failed deliveries with exponential backoff.
type Notifier struct {
	store       *Store
	box         *secret.Box
	sender      *webhook.Sender
	interval    time.Duration
	maxAttempts int
	concurrency int
	logger      *slog.Logger
}

func NewNotifier(store *Store, box *secret.Box, sender *webhook.Sender, interval time.Duration, maxAttempts int, logger *slog.Logger) *Notifier {
	if interval <= 0 {
		interval = time.Second
	}
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	return &Notifier{store: store, box: box, sender: sender, interval: interval, maxAttempts: maxAttempts, concurrency: 8, logger: logger}
}

// Run loops until the context is canceled.
func (n *Notifier) Run(ctx context.Context) {
	t := time.NewTicker(n.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n.tick(ctx)
		}
	}
}

func (n *Notifier) tick(ctx context.Context) {
	if err := n.enqueue(ctx); err != nil {
		n.logger.Error("mps: failed to enqueue notifications", "error", err)
	}
	if err := n.deliver(ctx); err != nil {
		n.logger.Error("mps: failed to deliver notifications", "error", err)
	}
}

func eventAllowed(allowed []string, event string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if a == event || a == "*" {
			return true
		}
	}
	return false
}

func (n *Notifier) enqueue(ctx context.Context) error {
	jobs, err := n.store.JobsPendingNotification(ctx, 100)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		event := EventTypeForJob(job.Type)
		url := ""
		if job.PipelineID != 0 {
			if p, err := n.store.GetPipeline(ctx, job.PipelineID); err == nil {
				cfg := p.NotifyConfig
				if strings.EqualFold(cfg.Type, "Webhook") && cfg.URL != "" && eventAllowed(cfg.Events, event) {
					url = cfg.URL
				}
			}
		}
		if url != "" {
			env := EventEnvelope{Events: []Event{{
				EventType: event, UserID: job.TenantID, JobID: job.ID, JobType: job.Type, State: job.State,
				Code: job.Code, Message: job.Message, Input: job.Input, OutputBucket: job.OutputBucket,
				OutputLocation: job.OutputLocation, Outputs: job.Outputs, Snapshots: job.Snapshots,
				Sprite: job.Sprite, MediaInfo: job.MediaInfo, Analysis: job.Analysis, UserData: job.UserData,
				CreateTime: job.CreatedAt, StartTime: job.StartedAt, FinishTime: job.FinishedAt,
			}}}
			payload, err := json.Marshal(env)
			if err != nil {
				n.logger.Error("mps: failed to encode event", "job_id", job.ID, "error", err)
				continue
			}
			if err := n.store.NotifyJob(ctx, &Notification{JobID: job.ID, EventType: event, URL: url, Payload: string(payload)}); err != nil {
				n.logger.Error("mps: failed to queue notification", "job_id", job.ID, "error", err)
				continue
			}
		} else if err := n.store.ClearNotifyPending(ctx, job.ID); err != nil {
			return err
		}
	}
	return nil
}

// deliver sends the notifications that are due. Deliveries run
// concurrently, so one slow callback does not hold up the others
// (DESIGN-PLATFORM.md 9.1).
func (n *Notifier) deliver(ctx context.Context) error {
	due, err := n.store.DueNotifications(ctx, 50)
	if err != nil {
		return err
	}
	sem := make(chan struct{}, n.concurrency)
	var wg sync.WaitGroup
	for _, item := range due {
		wg.Add(1)
		go func(item Notification) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			n.deliverOne(ctx, item)
		}(item)
	}
	wg.Wait()
	return nil
}

func (n *Notifier) deliverOne(ctx context.Context, item Notification) {
	secretValue := ""
	if job, err := n.store.GetJob(ctx, item.JobID); err == nil && job.PipelineID != 0 {
		if p, err := n.store.GetPipeline(ctx, job.PipelineID); err == nil {
			secretValue, _ = n.box.Decrypt(p.NotifyConfig.Secret)
		}
	}
	err := n.sender.Send(ctx, webhook.Delivery{URL: item.URL, Secret: secretValue, Event: item.EventType, Payload: []byte(item.Payload)})
	attempts := item.Attempts + 1
	if err == nil {
		if e := n.store.MarkNotification(ctx, item.ID, "Success", attempts, 0, ""); e != nil {
			n.logger.Error("mps: failed to record notification", "id", item.ID, "error", e)
		}
		n.logger.Info("mps: notification delivered", "job_id", item.JobID, "event", item.EventType, "url", item.URL, "attempts", attempts)
		return
	}
	status := "Pending"
	next := time.Now().Add(backoff(attempts)).UnixMilli()
	if attempts >= n.maxAttempts {
		status = "Failed"
		next = 0
		n.logger.Error("mps: notification gave up", "job_id", item.JobID, "event", item.EventType, "url", item.URL, "attempts", attempts, "error", err)
	} else {
		n.logger.Warn("mps: notification failed", "job_id", item.JobID, "attempts", attempts, "error", err)
	}
	if e := n.store.MarkNotification(ctx, item.ID, status, attempts, next, err.Error()); e != nil {
		n.logger.Error("mps: failed to record notification", "id", item.ID, "error", e)
	}
}

func backoff(attempt int) time.Duration {
	d := time.Duration(1<<uint(attempt-1)) * 2 * time.Second
	if d > 5*time.Minute {
		d = 5 * time.Minute
	}
	return d
}
