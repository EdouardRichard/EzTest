package llmapp

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/EdouardRichard/EzTest/backend/internal/llm/domain"
	"github.com/EdouardRichard/EzTest/backend/internal/platform"
)

// ProbeResult reports evidence from this run separately from the effective
// values. A timeout, refusal, or missing usage signal cannot prove absence.
type ProbeResult struct {
	Model  llm.Model
	Checks map[string]string
}

func (s *Service) probeTarget(ctx context.Context, configID, modelID int64) (llm.Model, error) {
	models, err := s.repo.ListModelsByConfig(ctx, configID)
	if err != nil {
		return llm.Model{}, mapRepositoryError(err)
	}
	for _, m := range models {
		if m.ID == modelID && m.ConfigID == configID {
			if !m.Selectable() {
				return llm.Model{}, platform.Conflict("model is not active")
			}
			return m, nil
		}
	}
	return llm.Model{}, platform.NotFound("llm model")
}

// ProbeModel bypasses the runtime capability gate deliberately. Only synthetic
// inputs go to the configured provider. The tool declaration has no executor.
func (s *Service) ProbeModel(ctx context.Context, configID, modelID, actorID int64) (ProbeResult, error) {
	var result ProbeResult
	cfg, err := s.GetConfig(ctx, configID)
	if err != nil {
		return result, err
	}
	if s.chat == nil || cfg.Status == llm.StatusDisabled {
		return result, platform.Conflict("LLM configuration is unavailable")
	}
	target, err := s.probeTarget(ctx, configID, modelID)
	if err != nil {
		return result, err
	}
	cfg.MaxRetries = 0
	cfg.ThinkingType = llm.ThinkingTypeAuto
	cfg.ReasoningEffort = llm.ReasoningEffortNone
	checks := make(map[string]string)
	check := func(key string, msg ChatMessage, tools []ToolDefinition, valid func(ChatResponse) bool) {
		child, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		response, err := s.chat.Chat(child, cfg, ChatRequest{Model: target.Model, Messages: []ChatMessage{msg}, Tools: tools, MaxOutputTokens: 512})
		switch {
		case err != nil:
			checks[key] = "error"
		case valid(response):
			checks[key] = "verified"
		default:
			checks[key] = "inconclusive"
		}
	}
	img, expected := probeImage()
	check("vision", ChatMessage{Role: "user", Content: "Read the six vertical stripes in the image from left to right. Reply only with six English color names separated by spaces. Choices: red green blue yellow black white.", Images: []ChatImage{img}}, nil, func(r ChatResponse) bool {
		words := strings.FieldsFunc(strings.ToLower(r.Content), func(c rune) bool { return c < 'a' || c > 'z' })
		return strings.Join(words, " ") == expected
	})
	tool := ToolDefinition{Name: "verify_number", Description: "Return the provided number", Parameters: []byte(`{"type":"object","properties":{"number":{"type":"integer"}},"required":["number"],"additionalProperties":false}`)}
	check("tools", ChatMessage{Role: "user", Content: "Call verify_number with number 37. Do not answer with text."}, []ToolDefinition{tool}, func(r ChatResponse) bool {
		var args struct {
			Number int `json:"number"`
		}
		return len(r.ToolCalls) == 1 && r.ToolCalls[0].Name == tool.Name && json.Unmarshal([]byte(r.ToolCalls[0].Arguments), &args) == nil && args.Number == 37
	})
	cfg.ReasoningEffort = llm.ReasoningEffortHigh
	if levels := target.Capabilities.ReasoningLevels; len(levels) > 0 {
		cfg.ReasoningEffort = levels[0]
	}
	check("reasoning", ChatMessage{Role: "user", Content: "What is the remainder of 437 times 239 divided by 31? Reply only with the number."}, nil, func(r ChatResponse) bool {
		return strings.TrimSpace(r.ReasoningContent) != "" || len(r.ReasoningItems) > 0 || r.Usage["reasoning_tokens"] > 0
	})
	if err := ctx.Err(); err != nil {
		return result, err
	}
	// Reject stale writes after slow requests, including a changed gateway.
	latest, err := s.GetConfig(ctx, configID)
	if err != nil {
		return result, err
	}
	current, err := s.probeTarget(ctx, configID, modelID)
	if err != nil {
		return result, err
	}
	if !latest.UpdatedAt.Equal(cfg.UpdatedAt) || !current.UpdatedAt.Equal(target.UpdatedAt) {
		return result, platform.Conflict("model or configuration changed during probe")
	}
	caps := current.EffectiveCapabilities()
	changed := false
	apply := func(key string, value *bool, source *string) {
		if checks[key] == "verified" && *source != llm.SourceManual {
			*value = true
			*source = llm.SourceProbe
			changed = true
		}
	}
	apply("vision", &caps.SupportsVision, &caps.SupportsVisionSource)
	apply("tools", &caps.SupportsTools, &caps.SupportsToolsSource)
	apply("reasoning", &caps.SupportsReasoning, &caps.SupportsReasoningSource)
	if changed {
		current.Capabilities = caps
		current.SupportsVision = caps.SupportsVision
		current.SupportsTools = caps.SupportsTools
		current.UpdatedAt = s.clock.Now()
		current, err = s.repo.UpdateModel(ctx, current)
		if err != nil {
			return result, mapRepositoryError(err)
		}
	}
	s.recordModelAudit(ctx, "llm.model_probed", cfg.ID, cfg.Name, modelID, actorID, map[string]any{"checks": checks, "capability_sources": capabilitySources(caps)})
	return ProbeResult{Model: withModelView(current), Checks: checks}, nil
}

func probeImage() (ChatImage, string) {
	palette := []color.RGBA{{255, 0, 0, 255}, {0, 180, 0, 255}, {0, 0, 255, 255}, {255, 255, 0, 255}, {0, 0, 0, 255}, {255, 255, 255, 255}}
	names := strings.Fields("red green blue yellow black white")
	img := image.NewRGBA(image.Rect(0, 0, 384, 128))
	var expected []string
	for i, n := range rand.Perm(len(palette)) {
		draw.Draw(img, image.Rect(i*64, 0, (i+1)*64, 128), image.NewUniform(palette[n]), image.Point{}, draw.Src)
		expected = append(expected, names[n])
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return ChatImage{MIME: "image/png", Data: buf.Bytes()}, strings.Join(expected, " ")
}
