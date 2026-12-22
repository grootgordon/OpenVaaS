package vod

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/webhook"
)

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

// emit queues a tenant callback when the tenant has a callback URL and
// subscribed to the event type.
func (s *Service) emit(ctx context.Context, tenantID int64, eventType string, payload map[string]any) {
	st, err := s.store.GetSettings(ctx, tenantID)
	if err != nil || st.CallbackURL == "" || !eventAllowed(st.CallbackEvents, eventType) {
		return
	}
	payload["EventType"] = eventType
	payload["UserId"] = tenantID
	payload["EventTime"] = time.Now().UTC().Format(time.RFC3339)
	payload["RequestId"] = idgen.RequestID()
	raw, err := json.Marshal(payload)
	if err != nil {
		s.logger.Error("vod: failed to encode callback", "event", eventType, "error", err)
		return
	}
	if err := s.store.EnqueueCallback(ctx, tenantID, eventType, string(raw)); err != nil {
		s.logger.Error("vod: failed to queue callback", "event", eventType, "error", err)
	}
}

var validEvents = map[string]bool{
	EventUploadComplete: true, EventTranscodeComplete: true, EventSnapshotComplete: true,
	EventImageUploadComplete: true, EventFileUploadComplete: true, EventURLUploadComplete: true,
}

// SetMessageCallback configures the tenant's callback endpoint.
func (s *Service) SetMessageCallback(ctx context.Context, tenantID int64, url, authKey string, events []string) error {
	st, err := s.Settings(ctx, tenantID)
	if err != nil {
		return err
	}
	if url != "" && !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return openapi.InvalidParameter("CallbackURL must be an http(s) URL")
	}
	for _, e := range events {
		if !validEvents[e] {
			return openapi.InvalidParameter("EventTypes contains an unsupported event %q", e)
		}
	}
	st.CallbackURL = url
	if authKey != "" {
		st.CallbackKey = authKey
	}
	if events != nil {
		st.CallbackEvents = events
	}
	return s.store.UpsertSettings(ctx, st)
}

// MessageCallback is the tenant's callback configuration.
type MessageCallback struct {
	CallbackURL  string   `json:"CallbackURL"`
	AuthKey      string   `json:"AuthKey"`
	EventTypes   []string `json:"EventTypes"`
	MNSQueueName string   `json:"MNSQueueName"`
}

func (s *Service) GetMessageCallback(ctx context.Context, tenantID int64) (*MessageCallback, error) {
	st, err := s.Settings(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	key := ""
	if st.CallbackKey != "" {
		key = "******"
	}
	events := st.CallbackEvents
	if events == nil {
		events = []string{}
	}
	return &MessageCallback{CallbackURL: st.CallbackURL, AuthKey: key, EventTypes: events}, nil
}

// aliyunSignature is the Alibaba Cloud VOD compatible signature:
// hex(HMAC-SHA1(authKey, timestamp + "|" + body)).
func aliyunSignature(key, timestamp string, body []byte) string {
	mac := hmac.New(sha1.New, []byte(key))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("|"))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// DeliverCallbacks performs one delivery pass over due callbacks.
func (s *Service) DeliverCallbacks(ctx context.Context) error {
	due, err := s.store.DueCallbacks(ctx, 50)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: s.cfg.Callback.Timeout}
	for _, c := range due {
		st, err := s.store.GetSettings(ctx, c.TenantID)
		if err != nil || st.CallbackURL == "" {
			if err := s.store.MarkCallback(ctx, c.ID, "Failed", c.Attempts+1, 0, "callback URL is not configured"); err != nil {
				return err
			}
			continue
		}
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		body := []byte(c.Payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, st.CallbackURL, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		req.Header.Set("User-Agent", "openvod/1.0")
		req.Header.Set(webhook.HeaderTimestamp, ts)
		req.Header.Set(webhook.HeaderSignature, webhook.Sign(st.CallbackKey, ts, body))
		req.Header.Set(webhook.HeaderEvent, c.EventType)
		req.Header.Set(webhook.HeaderDelivery, idgen.RequestID())
		req.Header.Set("X-VOD-Timestamp", ts)
		req.Header.Set("X-VOD-Signature", aliyunSignature(st.CallbackKey, ts, body))

		attempts := c.Attempts + 1
		var sendErr error
		resp, err := client.Do(req)
		if err != nil {
			sendErr = err
		} else {
			respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
			resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				sendErr = &webhook.HTTPError{StatusCode: resp.StatusCode, Body: string(respBody)}
			}
		}
		if sendErr == nil {
			if err := s.store.MarkCallback(ctx, c.ID, "Success", attempts, 0, ""); err != nil {
				return err
			}
			s.logger.Info("vod: callback delivered", "event", c.EventType, "tenant_id", c.TenantID, "attempts", attempts)
			continue
		}
		status, next := "Pending", time.Now().Add(callbackBackoff(attempts)).UnixMilli()
		if attempts >= s.cfg.Callback.MaxAttempts {
			status, next = "Failed", 0
			s.logger.Error("vod: callback gave up", "event", c.EventType, "tenant_id", c.TenantID, "attempts", attempts, "error", sendErr)
		} else {
			s.logger.Warn("vod: callback failed", "event", c.EventType, "attempts", attempts, "error", sendErr)
		}
		if err := s.store.MarkCallback(ctx, c.ID, status, attempts, next, sendErr.Error()); err != nil {
			return err
		}
	}
	return nil
}

func callbackBackoff(attempt int) time.Duration {
	d := time.Duration(1<<uint(attempt-1)) * 2 * time.Second
	if d > 5*time.Minute {
		d = 5 * time.Minute
	}
	return d
}
