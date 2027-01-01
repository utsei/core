package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultModel is used when a provider carries no model and AI_MODEL is unset.
const DefaultModel = "@cf/meta/llama-3.2-11b-vision-instruct"

const (
	defaultTimeoutSeconds = 120
	defaultMaxTokens      = 4096
	maxResponseBytes      = 4 << 20
)

var ErrNotConfigured = errors.New("ai is not configured")

// Error is a non-2xx (or failed) result from the provider that served it.
type Error struct {
	Provider   string
	StatusCode int
	Code       string
	Message    string
}

func (e *Error) Error() string {
	where := "ai"
	if e.Provider != "" {
		where = "ai (" + e.Provider + ")"
	}
	if e.Code != "" {
		return fmt.Sprintf("%s: %s: %s (status %d)", where, e.Code, e.Message, e.StatusCode)
	}
	return fmt.Sprintf("%s: %s (status %d)", where, e.Message, e.StatusCode)
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Request is the non-streaming chat completion request.
type Request struct {
	Model            string    `json:"model,omitempty"`
	Input            []Message `json:"input"`
	Instructions     string    `json:"instructions,omitempty"`
	Temperature      *float64  `json:"temperature,omitempty"`
	MaxOutputTokens  int       `json:"max_output_tokens,omitempty"`
	TopP             *float64  `json:"top_p,omitempty"`
	Stream           bool      `json:"stream,omitempty"`
	SafetyIdentifier string    `json:"safety_identifier,omitempty"`
}

type ContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Content tolerates a plain string, a string slice, or content parts.
type Content []ContentPart

func (c *Content) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*c = nil
		return nil
	}
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*c = []ContentPart{{Type: "text", Text: single}}
		return nil
	}
	var parts []ContentPart
	if err := json.Unmarshal(data, &parts); err == nil {
		*c = parts
		return nil
	}
	var strs []string
	if err := json.Unmarshal(data, &strs); err == nil {
		*c = make([]ContentPart, 0, len(strs))
		for _, s := range strs {
			*c = append(*c, ContentPart{Type: "text", Text: s})
		}
		return nil
	}
	return fmt.Errorf("ai: unsupported content shape: %s", string(data))
}

type ResponseError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

type Response struct {
	Provider   string `json:"-"`
	ID         string `json:"id"`
	Model      string `json:"model"`
	OutputText string `json:"output_text"`
	Status     string `json:"status"`
	Usage      *Usage `json:"usage"`
}

// Text returns the assistant reply text.
func (r *Response) Text() string {
	if r == nil {
		return ""
	}
	return r.OutputText
}

// ProviderConfig configures one Cloudflare Worker endpoint+model the client may call.
// Providers are tried in order so backup Workers can be appended.
type ProviderConfig struct {
	Name      string
	Endpoint  string
	WorkerKey string
	Model     string
}

// ClientConfig holds Cloudflare Worker proxy settings.
type ClientConfig struct {
	Endpoint       string
	WorkerKey      string
	Model          string
	TimeoutSeconds int
}

type provider struct {
	cfg ProviderConfig
}

func normalizeProvider(cfg ProviderConfig) provider {
	cfg.Name = strings.TrimSpace(cfg.Name)
	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	cfg.WorkerKey = strings.TrimSpace(cfg.WorkerKey)
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.Name == "" {
		cfg.Name = "cloudflare-worker"
	}
	if cfg.Model == "" {
		cfg.Model = DefaultModel
	}
	return provider{cfg: cfg}
}

func (p provider) configured() bool {
	if p.cfg.Endpoint == "" || p.cfg.WorkerKey == "" {
		return false
	}
	parsed, err := url.Parse(p.cfg.Endpoint)
	return err == nil && parsed.Scheme != "" && parsed.Host != ""
}

// Client calls configured Worker providers in order and falls through on failure.
type Client struct {
	providers  []provider
	httpClient *http.Client
}

func NewClient(providers []ProviderConfig, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = defaultTimeoutSeconds * time.Second
	}
	client := &Client{
		httpClient: &http.Client{
			Timeout: timeout,
			// Never follow redirects to avoid leaking x-token to another host.
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	for _, cfg := range providers {
		if p := normalizeProvider(cfg); p.configured() {
			client.providers = append(client.providers, p)
		}
	}
	return client
}

// NewClientFromConfig builds a Cloudflare Worker client from AI_ENDPOINT and AI_WORKER_KEY.
func NewClientFromConfig(cfg ClientConfig) (*Client, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	workerKey := strings.TrimSpace(cfg.WorkerKey)
	if endpoint == "" || workerKey == "" {
		return nil, fmt.Errorf("%w: AI_ENDPOINT and AI_WORKER_KEY must be set", ErrNotConfigured)
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("%w: AI_ENDPOINT must be a full URL", ErrNotConfigured)
	}
	timeoutSeconds := cfg.TimeoutSeconds
	if timeoutSeconds <= 0 {
		timeoutSeconds = defaultTimeoutSeconds
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultModel
	}
	return NewClient([]ProviderConfig{{
		Name:      "cloudflare-worker",
		Endpoint:  endpoint,
		WorkerKey: workerKey,
		Model:     model,
	}}, time.Duration(timeoutSeconds)*time.Second), nil
}

// NewClientFromEnv builds a client from AI_ENDPOINT, AI_WORKER_KEY, AI_MODEL, and AI_TIMEOUT_SECONDS.
func NewClientFromEnv() (*Client, error) {
	timeoutSeconds := defaultTimeoutSeconds
	if raw := strings.TrimSpace(os.Getenv("AI_TIMEOUT_SECONDS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			timeoutSeconds = parsed
		}
	}
	return NewClientFromConfig(ClientConfig{
		Endpoint:       os.Getenv("AI_ENDPOINT"),
		WorkerKey:      os.Getenv("AI_WORKER_KEY"),
		Model:          os.Getenv("AI_MODEL"),
		TimeoutSeconds: timeoutSeconds,
	})
}

// CreateResponse tries each configured Worker provider in order and returns the first success.
func (c *Client) CreateResponse(ctx context.Context, req Request) (*Response, error) {
	if c == nil || len(c.providers) == 0 {
		return nil, fmt.Errorf("%w: no configured provider", ErrNotConfigured)
	}
	if len(req.Input) == 0 {
		return nil, &Error{StatusCode: http.StatusBadRequest, Code: "BAD_REQUEST", Message: "input must contain at least one message"}
	}
	if req.Stream {
		return nil, &Error{StatusCode: http.StatusBadRequest, Code: "BAD_REQUEST", Message: "streaming is not supported by this client"}
	}
	if req.MaxOutputTokens <= 0 {
		req.MaxOutputTokens = defaultMaxTokens
	}

	var lastErr error
	for _, p := range c.providers {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resp, err := c.createWithProvider(ctx, p, req)
		if err == nil {
			resp.Provider = p.cfg.Name
			return resp, nil
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		lastErr = err
	}
	return nil, lastErr
}

func (c *Client) createWithProvider(ctx context.Context, p provider, req Request) (*Response, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = p.cfg.Model
	}

	messages := make([]Message, 0, len(req.Input)+1)
	if strings.TrimSpace(req.Instructions) != "" {
		messages = append(messages, Message{Role: "system", Content: req.Instructions})
	}
	messages = append(messages, req.Input...)

	payload, err := json.Marshal(struct {
		Model       string    `json:"model"`
		Messages    []Message `json:"messages"`
		MaxTokens   int       `json:"max_tokens,omitempty"`
		Temperature *float64  `json:"temperature,omitempty"`
		TopP        *float64  `json:"top_p,omitempty"`
	}{
		Model:       model,
		Messages:    messages,
		MaxTokens:   req.MaxOutputTokens,
		Temperature: req.Temperature,
		TopP:        req.TopP,
	})
	if err != nil {
		return nil, fmt.Errorf("ai (%s): encode request: %w", p.cfg.Name, err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("ai (%s): build request: %w", p.cfg.Name, err)
	}
	httpReq.Header.Set("x-token", p.cfg.WorkerKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("ai (%s): request failed: %w", p.cfg.Name, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("ai (%s): read response: %w", p.cfg.Name, err)
	}
	if len(body) > maxResponseBytes {
		return nil, &Error{Provider: p.cfg.Name, StatusCode: resp.StatusCode, Code: "RESPONSE_TOO_LARGE", Message: "response exceeds size limit"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		code, message := parseError(body)
		if message == "" {
			message = http.StatusText(resp.StatusCode)
		}
		return nil, &Error{Provider: p.cfg.Name, StatusCode: resp.StatusCode, Code: code, Message: message}
	}

	var cc struct {
		ID       string          `json:"id"`
		Model    string          `json:"model"`
		Response json.RawMessage `json:"response"`
		Choices  []struct {
			Message struct {
				Content Content `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &cc); err != nil {
		return nil, fmt.Errorf("ai (%s): decode response: %w", p.cfg.Name, err)
	}

	var b strings.Builder
	if len(cc.Choices) > 0 {
		for _, part := range cc.Choices[0].Message.Content {
			b.WriteString(part.Text)
		}
	} else if len(cc.Response) > 0 && string(cc.Response) != "null" {
		var s string
		if err := json.Unmarshal(cc.Response, &s); err == nil {
			b.WriteString(s)
		} else {
			b.Write(cc.Response)
		}
	}

	outModel := strings.TrimSpace(cc.Model)
	if outModel == "" {
		outModel = model
	}
	out := &Response{
		ID:         cc.ID,
		Model:      outModel,
		OutputText: b.String(),
		Status:     "completed",
	}
	if cc.Usage != nil {
		out.Usage = &Usage{
			InputTokens:  cc.Usage.PromptTokens,
			OutputTokens: cc.Usage.CompletionTokens,
			TotalTokens:  cc.Usage.TotalTokens,
		}
	}
	return out, nil
}

// Chat is CreateResponse plus Text(): the reply string for a message list.
func (c *Client) Chat(ctx context.Context, messages []Message, safetyIdentifier string) (string, error) {
	resp, err := c.CreateResponse(ctx, Request{
		Input:            messages,
		MaxOutputTokens:  defaultMaxTokens,
		SafetyIdentifier: safetyIdentifier,
	})
	if err != nil {
		return "", err
	}
	text := resp.Text()
	if strings.TrimSpace(text) == "" {
		return "", &Error{Provider: resp.Provider, StatusCode: http.StatusOK, Code: "EMPTY_RESPONSE", Message: "response contained no text"}
	}
	return text, nil
}

func parseError(body []byte) (string, string) {
	var envelope struct {
		Error *ResponseError `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil && envelope.Error != nil {
		return envelope.Error.Code, envelope.Error.Message
	}
	var classic struct {
		Errors []ResponseError `json:"errors"`
	}
	if err := json.Unmarshal(body, &classic); err == nil && len(classic.Errors) > 0 {
		return classic.Errors[0].Code, classic.Errors[0].Message
	}
	var plain struct {
		Error   string `json:"error"`
		Details string `json:"details"`
	}
	if err := json.Unmarshal(body, &plain); err == nil && plain.Error != "" {
		if plain.Details != "" {
			return plain.Error, plain.Error + ": " + plain.Details
		}
		return plain.Error, plain.Error
	}
	return "", strings.TrimSpace(string(body))
}
