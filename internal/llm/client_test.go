package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

func sseChunk(text string) string {
	escaped := strings.ReplaceAll(text, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = strings.ReplaceAll(escaped, "\n", `\n`)
	return fmt.Sprintf("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"%s\"}]}}]}\n\n", escaped)
}

func TestExplainStreamHidesImageTagAndParsesQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("missing bearer token")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			sseChunk("猫 [ねこ] – кіт\n\nДомашня тварина.") +
				sseChunk("\n\n[IM") +
				sseChunk("G: 猫 動物 写真]"),
		))
	}))
	defer srv.Close()

	var partials []string
	res, err := newTestClient(srv).ExplainStream(context.Background(), "猫", func(p string) {
		partials = append(partials, p)
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	for _, p := range partials {
		if strings.Contains(p, "[IMG") || strings.Contains(p, "[IM") {
			t.Fatalf("partial leaked image tag: %q", p)
		}
	}
	if res.Answer != "猫 [ねこ] – кіт\n\nДомашня тварина." {
		t.Fatalf("unexpected answer: %q", res.Answer)
	}
	if res.ImageQuery != "猫 動物 写真" {
		t.Fatalf("unexpected image query: %q", res.ImageQuery)
	}
}

func TestExplainStreamNotJapanese(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(sseChunk("Я пояснюю тільки японські слова.\n[IMG: NONE]")))
	}))
	defer srv.Close()

	res, err := newTestClient(srv).Explain(context.Background(), "привіт")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Answer != notJapaneseMessage || res.ImageQuery != "" {
		t.Fatalf("unexpected non-japanese response: %+v", res)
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
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(sseChunk("桜 [さくら] – сакура\n\nВишня.\n[IMG: 桜 花 写真]")))
	}))
	defer srv.Close()

	res, err := newTestClient(srv).Explain(context.Background(), "桜")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Answer != "桜 [さくら] – сакура\n\nВишня." || res.ImageQuery != "桜 花 写真" || calls.Load() != 2 {
		t.Fatalf("unexpected result=%+v calls=%d", res, calls.Load())
	}
}
