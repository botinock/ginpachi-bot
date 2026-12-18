package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type staticToken string

func (s staticToken) GetToken(context.Context) (string, error) { return string(s), nil }

type rewriteTransport struct {
	targetURL string
	base      http.RoundTripper
}

func (rt rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	newReq, err := http.NewRequestWithContext(req.Context(), req.Method, rt.targetURL, req.Body)
	if err != nil {
		return nil, err
	}
	newReq.Header = cloned.Header
	return rt.base.RoundTrip(newReq)
}

func newTestClient(srv *httptest.Server) *Client {
	hc := &http.Client{
		Transport: rewriteTransport{targetURL: srv.URL, base: srv.Client().Transport},
	}
	return NewClient(Config{
		UseVertexAI: true,
		ProjectID:   "test-project",
		Location:    "global",
		MaxAttempts: 3,
		RetryDelay:  time.Millisecond,
	}, staticToken("tok"), hc)
}

func TestExplainValidJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("missing bearer token")
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{\"answer\":\"猫 [ねこ] – Кіт\",\"should_search_image\":true}"}]}}]}`))
	}))
	defer srv.Close()

	res, err := newTestClient(srv).Explain(context.Background(), "猫")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Answer != "猫 [ねこ] – Кіт" || !res.ShouldSearchImage {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestExplainInvalidJSONFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"plain fallback"}]}}]}`))
	}))
	defer srv.Close()

	res, err := newTestClient(srv).Explain(context.Background(), "猫")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Answer != "plain fallback" || res.ShouldSearchImage {
		t.Fatalf("unexpected fallback: %+v", res)
	}
}

func TestExplainNoRetryOn402(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"code":402,"message":"depleted"}}`))
	}))
	defer srv.Close()

	_, err := newTestClient(srv).Explain(context.Background(), "猫")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 402 {
		t.Fatalf("expected APIError 402, got %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

func TestExplainRetries503ThenSucceeds(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":503,"message":"unavailable"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{\"answer\":\"桜\",\"should_search_image\":true}"}]}}]}`))
	}))
	defer srv.Close()

	res, err := newTestClient(srv).Explain(context.Background(), "桜")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Answer != "桜" || !res.ShouldSearchImage || calls.Load() != 2 {
		t.Fatalf("unexpected result=%+v calls=%d", res, calls.Load())
	}
}
