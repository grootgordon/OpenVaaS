package webhook

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSignAndVerify(t *testing.T) {
	body := []byte(`{"Events":[{"JobId":"1"}]}`)
	ts := "1700000000"
	sig := Sign("secret", ts, body)
	now := time.Unix(1700000010, 0)
	if !Verify("secret", ts, body, sig, now, time.Minute) {
		t.Errorf("valid signature rejected")
	}
	if Verify("other", ts, body, sig, now, time.Minute) {
		t.Errorf("wrong secret accepted")
	}
	if Verify("secret", ts, []byte(`{"Events":[]}`), sig, now, time.Minute) {
		t.Errorf("tampered body accepted")
	}
	if Verify("secret", ts, body, sig, now.Add(2*time.Minute), time.Minute) {
		t.Errorf("stale timestamp accepted")
	}
	if Verify("secret", "not-a-number", body, sig, now, time.Minute) {
		t.Errorf("malformed timestamp accepted")
	}
}

func TestSenderDeliversSignedRequest(t *testing.T) {
	var got struct {
		event, sig, ts, delivery, body string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.event, got.sig, got.ts, got.delivery, got.body = r.Header.Get(HeaderEvent), r.Header.Get(HeaderSignature),
			r.Header.Get(HeaderTimestamp), r.Header.Get(HeaderDelivery), string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := NewSender(5 * time.Second)
	attempts, err := s.SendWithRetry(context.Background(), Delivery{URL: srv.URL, Secret: "k", Event: "TranscodeComplete", Payload: []byte(`{"a":1}`)})
	if err != nil || attempts != 1 {
		t.Fatalf("SendWithRetry = %d, %v", attempts, err)
	}
	if got.event != "TranscodeComplete" || got.delivery == "" || got.body != `{"a":1}` {
		t.Errorf("unexpected request: %+v", got)
	}
	if !Verify("k", got.ts, []byte(got.body), got.sig, time.Now(), time.Minute) {
		t.Errorf("delivered signature does not verify")
	}
}

func TestSenderRetriesAndGivesUp(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	s := NewSender(time.Second)
	s.MaxAttempts = 3
	s.Backoff = func(int) time.Duration { return time.Millisecond }
	attempts, err := s.SendWithRetry(context.Background(), Delivery{URL: srv.URL, Payload: []byte("{}")})
	if err == nil || attempts != 3 || calls != 3 {
		t.Fatalf("attempts = %d, calls = %d, err = %v", attempts, calls, err)
	}
	var he *HTTPError
	if e, ok := err.(*HTTPError); ok {
		he = e
	}
	if he == nil || he.StatusCode != 500 {
		t.Errorf("expected an HTTPError with status 500, got %v", err)
	}
}
