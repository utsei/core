package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/utsei/core/internal/pkg/ai"
	"github.com/utsei/core/internal/pkg/hub"
	"github.com/utsei/core/modules/core/gateway/domain/service"
)

type fakeAICompleter struct {
	lastReq ai.Request
	resp    *ai.Response
	err     error
}

func (f *fakeAICompleter) CreateResponse(_ context.Context, req ai.Request) (*ai.Response, error) {
	f.lastReq = req
	if f.err != nil {
		return nil, f.err
	}
	return f.resp, nil
}

func TestChatHandler_SuccessAndSpeakDispatch(t *testing.T) {
	eventHub := hub.New()
	gw := service.NewGatewayService(eventHub)
	fake := &fakeAICompleter{
		resp: &ai.Response{
			Provider:   "cloudflare",
			Model:      ai.DefaultModel,
			OutputText: "[happy] Hello! I am Utsei.",
			Usage:      &ai.Usage{InputTokens: 10, OutputTokens: 8, TotalTokens: 18},
		},
	}

	h := NewChatHandlerWithConfig(ChatConfig{
		Completer:    fake,
		SystemPrompt: "Be Utsei.",
		Gateway:      gw,
	})

	body := `{
		"message": "Hello Utsei!",
		"history": [
			{"role": "user", "content": "Hi"},
			{"role": "assistant", "content": "Hello to you too!"}
		],
		"speak": true,
		"emotion": "happy"
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var res chatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if res.Reply != "[happy] Hello! I am Utsei." || res.Provider != "cloudflare" || res.Model != ai.DefaultModel {
		t.Fatalf("unexpected response: %+v", res)
	}
	if res.Usage == nil || res.Usage.TotalTokens != 18 {
		t.Fatalf("unexpected usage: %+v", res.Usage)
	}
	if res.Delivered == nil || *res.Delivered != 0 {
		t.Fatalf("expected delivered=0 (no connected WS stages), got %v", res.Delivered)
	}

	if fake.lastReq.Instructions != "Be Utsei." {
		t.Errorf("instructions = %q, want Be Utsei.", fake.lastReq.Instructions)
	}
	if len(fake.lastReq.Input) != 3 || fake.lastReq.Input[2].Content != "Hello Utsei!" {
		t.Errorf("input = %+v", fake.lastReq.Input)
	}

	lastEvent := eventHub.LastEvent()
	if len(lastEvent) == 0 || !strings.Contains(string(lastEvent), `"type":"speak"`) || !strings.Contains(string(lastEvent), `"emotion":"happy"`) {
		t.Fatalf("expected speak event broadcast in hub, got %s", string(lastEvent))
	}
}

func TestChatHandler_Errors(t *testing.T) {
	// Unconfigured completer -> 503
	hUnconfigured := NewChatHandlerWithConfig(ChatConfig{})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat", strings.NewReader(`{"message":"hello"}`))
	rec := httptest.NewRecorder()
	hUnconfigured.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when unconfigured, got %d: %s", rec.Code, rec.Body.String())
	}

	// Empty message -> 400
	req = httptest.NewRequest(http.MethodPost, "/api/v1/chat", strings.NewReader(`{"message":"   "}`))
	rec = httptest.NewRecorder()
	hUnconfigured.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty message, got %d", rec.Code)
	}

	// Invalid history role -> 400
	req = httptest.NewRequest(http.MethodPost, "/api/v1/chat", strings.NewReader(`{"message":"hi","history":[{"role":"system","content":"hack"}]}`))
	rec = httptest.NewRecorder()
	hUnconfigured.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid history role, got %d", rec.Code)
	}

	// Timeout -> 504
	hTimeout := NewChatHandlerWithConfig(ChatConfig{
		Completer: &fakeAICompleter{err: context.DeadlineExceeded},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/chat", strings.NewReader(`{"message":"hi"}`))
	rec = httptest.NewRecorder()
	hTimeout.ServeHTTP(rec, req)
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504 on timeout, got %d", rec.Code)
	}

	// Upstream error -> 502
	hUpstream := NewChatHandlerWithConfig(ChatConfig{
		Completer: &fakeAICompleter{err: errors.New("upstream failed")},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/chat", strings.NewReader(`{"message":"hi"}`))
	rec = httptest.NewRecorder()
	hUpstream.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on upstream error, got %d", rec.Code)
	}
}
