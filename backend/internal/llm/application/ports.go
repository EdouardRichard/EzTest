// Package llmapp is the application layer for LLM gateway configuration: config
// CRUD, connectivity testing and the model catalog.
package llmapp

import (
	"context"

	"github.com/EdouardRichard/EzTest/backend/internal/llm/domain"
)

// RemoteModel is one model reported by an OpenAI-compatible upstream.
type RemoteModel struct {
	// Metadata distinguishes an omitted capability from an explicit false.
	Metadata            *llm.Capabilities
	ID                  string
	ContextWindow       int
	MaxOutput           int
	SupportsTools       bool
	SupportsVision      bool
	SupportsReasoning   bool
	SupportsPromptCache bool
}

// TestResult is the outcome of a connectivity test. Error is only set when the
// client could describe a failure without an error return.
type TestResult struct {
	OK        bool
	LatencyMS int64
	Models    []RemoteModel
	Error     string
}

// Client talks to an OpenAI-compatible upstream. Implementations must never
// include the configured API key (or request headers) in returned errors.
type Client interface {
	ListModels(ctx context.Context, cfg llm.Config) ([]RemoteModel, error)
	Test(ctx context.Context, cfg llm.Config) (TestResult, error)
}

// ChatClient is the OpenAI-compatible transport used by the agent runtime:
// Chat performs one completion and Stream performs one streaming completion
// against the protocol selected from cfg. Implementations must never include
// the configured API key (or request headers) in returned errors, and must
// classify context-window overflows with ErrContextOverflow.
type ChatClient interface {
	Chat(ctx context.Context, cfg llm.Config, req ChatRequest) (ChatResponse, error)
	Stream(ctx context.Context, cfg llm.Config, req ChatRequest, onDelta func(Delta)) error
}

// SettingsReader is the small settings port consumed by the chat gateway for
// llm.request_timeout_seconds and llm.max_retries.
type SettingsReader interface {
	Int(ctx context.Context, key string) (int64, error)
}

// ConfigInput is a partial config used by both create (nil fields take the P0
// defaults) and update (nil fields keep the stored value; a non-nil empty
// string clears api_key/headers).
type ConfigInput struct {
	Name            *string
	Provider        *string
	Protocol        *string
	BaseURL         *string
	APIKey          *string
	Headers         *map[string]string
	TimeoutSeconds  *int
	MaxRetries      *int
	IsDefault       *bool
	Status          *string
	ThinkingType    *string
	ReasoningEffort *string
	DefaultModelID  *int64
}

// ModelInput is the manual-model create payload. The full 0.2.1 capability set
// is accepted so an administrator can describe gateways whose /models response
// does not report capabilities (spec §7.3).
type ModelInput struct {
	Model               string
	ContextWindow       int
	MaxOutput           int
	SupportsTools       bool
	SupportsVision      bool
	SupportsReasoning   bool
	SupportsPromptCache bool
}

// ModelPatch is a partial model update: nil fields keep the stored value. It
// backs the per-model parameter/capability editor; there is no rename. Writing
// ContextWindow/MaxOutput marks that field's source as manual (A §4.3).
type ModelPatch struct {
	ContextWindow       *int
	MaxOutput           *int64
	SupportsTools       *bool
	SupportsVision      *bool
	SupportsReasoning   *bool
	SupportsPromptCache *bool
	Deprecated          *bool
}

// UpdateModelParams is the per-model numeric-parameter update used by the
// catalog editor: nil keeps the stored value, a supplied value is persisted
// with its field source set to manual (A §4.3).
type UpdateModelParams struct {
	ContextWindow *int64
	MaxOutput     *int64
}
