package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type recordedWorkerRequest struct {
	path        string
	token       string
	contentType string
	body        map[string]any
}

func workerTestServer(t *testing.T, requests *[]recordedWorkerRequest) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		*requests = append(*requests, recordedWorkerRequest{
			path:        r.URL.Path,
			token:       r.Header.Get("x-token"),
			contentType: r.Header.Get("Content-Type"),
			body:        body,
		})

		if strings.Contains(r.URL.Path, "/dead") {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate_limited","details":"worker exhausted"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-1",
			"model":"@cf/meta/llama-3.2-11b-vision-instruct",
			"choices":[{"message":{"role":"assistant","content":"[happy] Hello there!"}}],
			"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}
		}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCreateResponse(t *testing.T) {
	var requests []recordedWorkerRequest
	srv := workerTestServer(t, &requests)

	client, err := NewClientFromConfig(ClientConfig{
		Endpoint:  srv.URL + "/",
		WorkerKey: "worker-secret",
	})
	if err != nil {
		t.Fatalf("NewClientFromConfig: %v", err)
	}

	resp, err := client.CreateResponse(context.Background(), Request{
		Instructions:    "Be friendly.",
		Input:           []Message{{Role: "user", Content: "Hello"}},
		MaxOutputTokens: 256,
	})
	if err != nil {
		t.Fatalf("CreateResponse: %v", err)
	}
	if len(requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(requests))
	}
	rec := requests[0]
	if rec.path != "/" || rec.token != "worker-secret" || rec.contentType != "application/json" {
		t.Errorf("request metadata = %+v", rec)
	}
	if rec.body["model"] != DefaultModel || rec.body["max_tokens"] != float64(256) {
		t.Errorf("body = %+v", rec.body)
	}
	msgs, ok := rec.body["messages"].([]any)
	if !ok || len(msgs) != 2 {
		t.Fatalf("messages = %+v, want system + user", rec.body["messages"])
	}
	if resp.Text() != "[happy] Hello there!" {
		t.Errorf("Text() = %q", resp.Text())
	}
	if resp.Provider != "cloudflare-worker" || resp.Usage == nil || resp.Usage.TotalTokens != 15 {
		t.Errorf("resp = %+v usage=%+v", resp, resp.Usage)
	}
}

func TestFallsThroughToNextWorker(t *testing.T) {
	var requests []recordedWorkerRequest
	srv := workerTestServer(t, &requests)

	client := NewClient([]ProviderConfig{
		{Name: "primary", Endpoint: srv.URL + "/dead", WorkerKey: "dead-key", Model: "model-a"},
		{Name: "backup", Endpoint: srv.URL + "/live", WorkerKey: "live-key", Model: "model-b"},
		{Name: "skipped", Endpoint: srv.URL + "/live", WorkerKey: ""},
	}, time.Second)

	resp, err := client.CreateResponse(context.Background(), Request{
		Input: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("CreateResponse: %v", err)
	}
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(requests))
	}
	if requests[1].token != "live-key" || requests[1].body["model"] != "model-b" {
		t.Errorf("backup request = %+v", requests[1])
	}
	if resp.Provider != "backup" {
		t.Errorf("Provider = %q, want backup", resp.Provider)
	}
}

func TestAllWorkersFailReturnsLastError(t *testing.T) {
	var requests []recordedWorkerRequest
	srv := workerTestServer(t, &requests)

	client := NewClient([]ProviderConfig{
		{Name: "primary", Endpoint: srv.URL + "/dead", WorkerKey: "k1"},
		{Name: "backup", Endpoint: srv.URL + "/dead", WorkerKey: "k2"},
	}, time.Second)

	_, err := client.CreateResponse(context.Background(), Request{
		Input: []Message{{Role: "user", Content: "hi"}},
	})
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %T %v, want *Error", err, err)
	}
	if apiErr.Provider != "backup" || apiErr.StatusCode != http.StatusTooManyRequests || apiErr.Code != "rate_limited" {
		t.Errorf("apiErr = %+v", apiErr)
	}
}

func TestClientFromEnvWorkerResponseField(t *testing.T) {
	var gotPath, gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotToken = r.URL.Path, r.Header.Get("x-token")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":"hello worker"}`))
	}))
	defer srv.Close()

	t.Setenv("AI_ENDPOINT", srv.URL+"/")
	t.Setenv("AI_WORKER_KEY", "worker-secret")
	t.Setenv("AI_MODEL", DefaultModel)
	t.Setenv("AI_TIMEOUT_SECONDS", "30")

	client, err := NewClientFromEnv()
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	text, err := client.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, "")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if text != "hello worker" {
		t.Errorf("Chat = %q, want hello worker", text)
	}
	if gotPath != "/" || gotToken != "worker-secret" {
		t.Errorf("request = path %q x-token %q", gotPath, gotToken)
	}
}

func TestNotConfigured(t *testing.T) {
	t.Setenv("AI_ENDPOINT", "")
	t.Setenv("AI_WORKER_KEY", "")
	if _, err := NewClientFromEnv(); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("FromEnv err = %v, want ErrNotConfigured", err)
	}

	client := NewClient(nil, time.Second)
	if _, err := client.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, ""); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Chat err = %v, want ErrNotConfigured", err)
	}
}

func TestRejectsEmptyInputAndStream(t *testing.T) {
	client := NewClient([]ProviderConfig{{Endpoint: "https://example.invalid", WorkerKey: "k"}}, time.Second)
	if _, err := client.CreateResponse(context.Background(), Request{}); err == nil {
		t.Error("empty input: want error")
	}
	if _, err := client.CreateResponse(context.Background(), Request{
		Input:  []Message{{Role: "user", Content: "hi"}},
		Stream: true,
	}); err == nil {
		t.Error("stream=true: want error")
	}
}
