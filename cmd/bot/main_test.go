package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/botinock/ginpachi-bot/internal/telegram"
)

type stubHandler struct {
	called bool
	gotID  int64
}

func (s *stubHandler) HandleUpdate(_ context.Context, upd telegram.Update) bool {
	s.called = true
	s.gotID = upd.UpdateID
	return true
}

func TestMuxHealthzAndWebhookAuth(t *testing.T) {
	h := &stubHandler{}
	mux := buildMux("/webhook", "topsecret", h)

	// /healthz
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("/healthz = %d %q", rec.Code, rec.Body.String())
	}

	// Wrong secret -> 401
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(`{"update_id":1}`))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "wrong")
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || h.called {
		t.Fatalf("expected 401 and handler not called, got %d called=%v", rec.Code, h.called)
	}

	// Valid secret -> 200 and handler called synchronously
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(`{"update_id":77}`))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "topsecret")
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !h.called || h.gotID != 77 {
		t.Fatalf("expected 200 and update_id=77, got %d called=%v id=%d", rec.Code, h.called, h.gotID)
	}
}
