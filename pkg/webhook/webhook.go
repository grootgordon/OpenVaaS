// Package webhook sends and verifies signed HTTP callbacks.
//
// Signature scheme (used for both MPS -> VOD and VOD -> tenant callbacks):
//
//	X-OpenVaaS-Timestamp: unix seconds
//	X-OpenVaaS-Signature: hex(HMAC-SHA1(secret, timestamp + "\n" + body))
//
// The receiver rejects timestamps outside a tolerance window and should
// de-duplicate deliveries by X-OpenVaaS-Delivery.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/httpx"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
)

const (
	HeaderTimestamp = "X-OpenVaaS-Timestamp"
	HeaderSignature = "X-OpenVaaS-Signature"
	HeaderEvent     = "X-OpenVaaS-Event"
	HeaderDelivery  = "X-OpenVaaS-Delivery"
)

// Sign computes the callback signature.
func Sign(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("\n"))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// Verify checks a callback signature and timestamp freshness.
func Verify(secret, timestamp string, body []byte, signature string, now time.Time, maxSkew time.Duration) bool {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	d := now.Sub(time.Unix(ts, 0))
	if d > maxSkew || d < -maxSkew {
		return false
	}
	expected := Sign(secret, timestamp, body)
	return hmac.Equal([]byte(expected), []byte(signature))
}

// Delivery is one callback request.
type Delivery struct {
	URL     string
	Secret  string
	Event   string
	Payload []byte
}

// Sender posts signed callbacks.
type Sender struct {
	HTTP        *http.Client
	Logger      *slog.Logger
	MaxAttempts int
	Backoff     func(attempt int) time.Duration
	Now         func() time.Time
}

func NewSender(timeout time.Duration) *Sender {
	return &Sender{
		HTTP:        &http.Client{Timeout: timeout, CheckRedirect: httpx.NoRedirect},
		Logger:      slog.Default(),
		MaxAttempts: 5,
		Backoff: func(attempt int) time.Duration {
			return time.Duration(1<<uint(attempt-1)) * 2 * time.Second
		},
		Now: time.Now,
	}
}

// HTTPError is returned for non-2xx responses.
type HTTPError struct {
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("webhook: callback returned HTTP %d", e.StatusCode)
}

// Send performs a single delivery attempt.
func (s *Sender) Send(ctx context.Context, d Delivery) error {
	ts := strconv.FormatInt(s.now().Unix(), 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(d.Payload))
	if err != nil {
		return fmt.Errorf("webhook: invalid destination")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "openvaas-webhook/1.0")
	req.Header.Set(HeaderTimestamp, ts)
	req.Header.Set(HeaderSignature, Sign(d.Secret, ts, d.Payload))
	req.Header.Set(HeaderEvent, d.Event)
	req.Header.Set(HeaderDelivery, idgen.RequestID())
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("webhook: callback request failed")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &HTTPError{StatusCode: resp.StatusCode, Body: string(body)}
	}
	return nil
}

// SendWithRetry delivers with exponential backoff. It returns the number of
// attempts made and the last error (nil on success).
func (s *Sender) SendWithRetry(ctx context.Context, d Delivery) (int, error) {
	attempts := s.MaxAttempts
	if attempts <= 0 {
		attempts = 1
	}
	var err error
	for i := 1; i <= attempts; i++ {
		err = s.Send(ctx, d)
		if err == nil {
			return i, nil
		}
		if ctx.Err() != nil {
			return i, ctx.Err()
		}
		if i == attempts {
			break
		}
		wait := s.Backoff(i)
		if s.Logger != nil {
			s.Logger.Warn("webhook delivery failed, retrying", "event", d.Event, "attempt", i, "error", err, "retry_in", wait)
		}
		select {
		case <-ctx.Done():
			return i, ctx.Err()
		case <-time.After(wait):
		}
	}
	return attempts, err
}

func (s *Sender) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}
