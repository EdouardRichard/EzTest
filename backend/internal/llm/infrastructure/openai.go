package llminfra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/EdouardRichard/EzTest/backend/internal/llm/application"
	"github.com/EdouardRichard/EzTest/backend/internal/llm/domain"
)

// DefaultTimeout bounds every upstream request made by the client. The
// per-config timeout_seconds govern execution in P1; P0 only needs a small
// connectivity probe.
const DefaultTimeout = 10 * time.Second

// probeModel is only used by Test when the upstream has no /models endpoint.
// Models discovered through GET {base}/models take precedence.
const probeModel = "gpt-4o-mini"

const (
	maxResponseBytes = 4 << 20
	maxErrorBytes    = 64 << 10
)

// Client is an OpenAI-compatible upstream client. It implements
// llmapp.Client.
type Client struct {
	http *http.Client
}

var _ llmapp.Client = (*Client)(nil)

// NewClient returns a client with no global HTTP timeout. Each request carries
// its own context deadline from the configured timeout_seconds (or
// DefaultTimeout), so long tool-calling completions are not cut off by the
// P0 probe bound.
func NewClient() *Client {
	return NewClientWithHTTPClient(&http.Client{})
}

// NewClientWithHTTPClient injects the underlying HTTP client (used by tests to
// exercise timeouts and httptest servers).
func NewClientWithHTTPClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	return &Client{http: httpClient}
}

// ListModels calls GET {base}/models and maps the OpenAI-compatible payload.
// Errors include the upstream status code but never the configured API key or
// response body.
func (c *Client) ListModels(ctx context.Context, cfg llm.Config) ([]llmapp.RemoteModel, error) {
	raw, err := c.do(ctx, cfg, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data   []remoteModelPayload `json:"data"`
		Models json.RawMessage      `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("decode llm models response failed: %w", err)
	}
	if payload.Data == nil && len(payload.Models) > 0 {
		if err := json.Unmarshal(payload.Models, &payload.Data); err != nil {
			return nil, fmt.Errorf("decode models array: %w", err)
		}
	}
	models := make([]llmapp.RemoteModel, 0, len(payload.Data))
	for _, item := range payload.Data {
		if strings.TrimSpace(item.ID) == "" {
			item.ID = item.Slug
		}
		name := strings.TrimSpace(item.ID)
		if name == "" {
			continue
		}
		models = append(models, item.remoteModel())
	}
	return models, nil
}

// Test probes the upstream: a successful GET {base}/models passes; otherwise a
// minimal request for the configured protocol is attempted (POST
// /chat/completions or POST /responses). Any failure is returned as a
// status-only error (the transport discards the upstream body).
func (c *Client) Test(ctx context.Context, cfg llm.Config) (llmapp.TestResult, error) {
	start := time.Now()
	models, modelsErr := c.ListModels(ctx, cfg)
	if modelsErr == nil {
		return llmapp.TestResult{
			OK:        true,
			LatencyMS: time.Since(start).Milliseconds(),
			Models:    models,
		}, nil
	}

	probeErr := c.probe(ctx, cfg)
	if probeErr == nil {
		return llmapp.TestResult{
			OK:        true,
			LatencyMS: time.Since(start).Milliseconds(),
		}, nil
	}

	return llmapp.TestResult{
			OK:        false,
			LatencyMS: time.Since(start).Milliseconds(),
			Error:     probeErr.Error(),
		}, fmt.Errorf("llm connectivity test failed: models: %v; probe: %v",
			modelsErr, probeErr.Error())
}

// probe attempts one minimal completion on the endpoint of the configured
// protocol. Unknown protocols fail closed instead of silently probing chat
// completions, which would report a false success for a Responses config.
func (c *Client) probe(ctx context.Context, cfg llm.Config) error {
	protocol, ok := llm.NormalizeProtocol(cfg.Protocol)
	if !ok {
		return fmt.Errorf("unknown llm protocol %q", cfg.Protocol)
	}
	if protocol == llm.ProtocolOpenAIResponses {
		return c.responsesProbe(ctx, cfg)
	}
	return c.chatProbe(ctx, cfg)
}

func (c *Client) chatProbe(ctx context.Context, cfg llm.Config) error {
	payload := map[string]any{
		"model": probeModel,
		"messages": []map[string]string{
			{"role": "user", "content": "ping"},
		},
		"max_tokens": 1,
		"stream":     false,
	}
	_, err := c.do(ctx, cfg, http.MethodPost, "/chat/completions", payload)
	return err
}

// responsesProbe posts the smallest valid Responses request: one user input
// message and a bounded output. It reuses the adapter payload types so the
// probe cannot drift from the real /responses wire shape.
func (c *Client) responsesProbe(ctx context.Context, cfg llm.Config) error {
	payload := responsesRequestPayload{
		Model: probeModel,
		Input: []any{
			responsesMessageItem{Role: "user", Content: "ping"},
		},
		MaxOutputTokens: 16,
		Stream:          false,
	}
	_, err := c.do(ctx, cfg, http.MethodPost, "/responses", payload)
	return err
}

// do performs one upstream request. The Authorization header is controlled
// exclusively by cfg.APIKey; custom headers cannot override it.
func (c *Client) do(ctx context.Context, cfg llm.Config, method, suffix string, payload any) ([]byte, error) {
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	request, err := c.newRequest(ctx, cfg, method, suffix, payload)
	if err != nil {
		return nil, err
	}

	response, err := c.http.Do(request)
	if err != nil {
		if isTimeout(err) {
			return nil, errors.New("llm provider request timed out")
		}
		var unknownHost *url.Error
		if errors.As(err, &unknownHost) {
			return nil, errors.New("llm provider request failed: " + unknownHost.Err.Error())
		}
		return nil, errors.New("llm provider request failed")
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxErrorBytes))
		return nil, fmt.Errorf("llm provider returned HTTP %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return nil, errors.New("read llm provider response failed")
	}
	return raw, nil
}

// newRequest builds one upstream HTTP request with the configured headers.
func (c *Client) newRequest(ctx context.Context, cfg llm.Config, method, suffix string, payload any) (*http.Request, error) {
	endpoint, err := endpointURL(cfg.BaseURL, suffix)
	if err != nil {
		return nil, errors.New("llm base url is invalid")
	}

	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, errors.New("encode llm request failed")
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, errors.New("build llm request failed")
	}
	request.Header.Set("Accept", "application/json")
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range cfg.Headers {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" || strings.EqualFold(trimmed, "authorization") {
			continue
		}
		request.Header.Set(trimmed, value)
	}
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	return request, nil
}

// endpointURL appends suffix to the configured base URL. Base URLs may or may
// not carry a trailing slash and often already include /v1.
func endpointURL(base, suffix string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return "", err
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("unsupported llm base url")
	}
	if parsed.User != nil {
		return "", errors.New("llm base url must not contain credentials")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + suffix
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

type remoteModelPayload struct {
	Slug                string          `json:"slug"`
	Levels              json.RawMessage `json:"supported_reasoning_levels"`
	ReasoningLevels     json.RawMessage `json:"reasoning_levels"`
	ID                  string          `json:"id"`
	ContextWindow       int             `json:"context_window"`
	MaxOutputTokens     int             `json:"max_output_tokens"`
	MaxOutput           int             `json:"max_output"`
	SupportsTools       *bool           `json:"supports_tools"`
	SupportsVision      *bool           `json:"supports_vision"`
	SupportsReasoning   *bool           `json:"supports_reasoning"`
	SupportsPromptCache *bool           `json:"supports_prompt_cache"`
	InputModalities     []string        `json:"input_modalities"`
	Capabilities        json.RawMessage `json:"capabilities"`
}

func (p remoteModelPayload) remoteModel() llmapp.RemoteModel {
	maxOutput := p.MaxOutputTokens
	if maxOutput <= 0 {
		maxOutput = p.MaxOutput
	}
	var nested struct {
		Vision              *bool    `json:"vision"`
		SupportsVision      *bool    `json:"supports_vision"`
		InputModalities     []string `json:"input_modalities"`
		FunctionCalling     *bool    `json:"function_calling"`
		SupportsTools       *bool    `json:"supports_tools"`
		Reasoning           *bool    `json:"reasoning"`
		PromptCache         *bool    `json:"prompt_cache"`
		SupportsReasoning   *bool    `json:"supports_reasoning"`
		SupportsPromptCache *bool    `json:"supports_prompt_cache"`
	}
	_ = json.Unmarshal(p.Capabilities, &nested)
	var meta llm.Capabilities
	vision, source := declared(p.SupportsVision, nested.SupportsVision, nested.Vision)
	modalities := p.InputModalities
	if len(modalities) == 0 {
		modalities = nested.InputModalities
	}
	if source == llm.SourceUnknown && len(modalities) > 0 {
		source = llm.SourceCatalog
		for _, modality := range modalities {
			if strings.EqualFold(strings.TrimSpace(modality), "image") {
				vision = true
				break
			}
		}
	}
	meta.SupportsVisionSource = source
	tools, source := declared(p.SupportsTools, nested.SupportsTools, nested.FunctionCalling)
	meta.SupportsToolsSource = source
	reasoning, source := declared(p.SupportsReasoning, nested.SupportsReasoning, nested.Reasoning)
	meta.ReasoningLevels = decodeEfforts(p.Levels, p.ReasoningLevels)
	if len(meta.ReasoningLevels) > 0 {
		meta.ReasoningLevelsSource = llm.SourceCatalog
		if source == llm.SourceUnknown {
			reasoning, source = true, llm.SourceCatalog
		}
	}
	meta.SupportsReasoningSource = source
	promptCache, source := declared(p.SupportsPromptCache, nested.SupportsPromptCache, nested.PromptCache)
	meta.SupportsPromptCacheSource = source
	return llmapp.RemoteModel{Metadata: &meta,
		ID:                  strings.TrimSpace(p.ID),
		ContextWindow:       p.ContextWindow,
		MaxOutput:           maxOutput,
		SupportsTools:       tools,
		SupportsVision:      vision,
		SupportsReasoning:   reasoning,
		SupportsPromptCache: promptCache,
	}
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// An explicit false wins over inferred capabilities, including the local catalog.
func declared(values ...*bool) (bool, string) {
	for _, value := range values {
		if value != nil {
			return *value, llm.SourceCatalog
		}
	}
	return false, llm.SourceUnknown
}

func decodeEfforts(fields ...json.RawMessage) []string {
	var levels []string
	for _, field := range fields {
		var entries []json.RawMessage
		if json.Unmarshal(field, &entries) != nil {
			continue
		}
		for _, entry := range entries {
			var level string
			if json.Unmarshal(entry, &level) != nil {
				var obj struct {
					Effort string `json:"effort"`
				}
				if json.Unmarshal(entry, &obj) != nil {
					continue
				}
				level = obj.Effort
			}
			if llm.ValidReasoningEffort(level) && level != llm.ReasoningEffortNone && !slices.Contains(levels, level) {
				levels = append(levels, level)
			}
		}
		if len(levels) > 0 {
			break
		}
	}
	return levels
}
