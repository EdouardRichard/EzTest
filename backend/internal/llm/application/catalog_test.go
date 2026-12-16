package llmapp

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/EdouardRichard/EzTest/backend/internal/llm/domain"
)

func TestCatalogResolutionAndDefault(t *testing.T) {
	svc, repo, client, _, _ := newTestService(t)
	ctx := context.Background()
	cfg, err := svc.CreateConfig(ctx, validCreate(), 1)
	if err != nil {
		t.Fatal(err)
	}
	missing := llm.Capabilities{SupportsVisionSource: llm.SourceUnknown, SupportsToolsSource: llm.SourceUnknown, SupportsReasoningSource: llm.SourceUnknown}
	client.models = []RemoteModel{{ID: "gateway/gpt-6.3-astra-high", Metadata: &missing}}
	rows, err := svc.RefreshModels(ctx, cfg.ID, 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("refresh: %v %v", err, rows)
	}
	m := rows[0]
	c := m.EffectiveCapabilities()
	if !m.SupportsVision || !m.SupportsTools || c.SupportsVisionSource != llm.SourceBuiltin || !slices.Contains(c.ReasoningLevels, "ultra") || m.ContextWindow != 272000 {
		t.Fatalf("missing inferred values: %+v", c)
	}
	effort := "ultra"
	if _, err = svc.UpdateConfig(ctx, cfg.ID, ConfigInput{DefaultModelID: &m.ID, ReasoningEffort: &effort}, 1); err != nil {
		t.Fatal(err)
	}
	if repo.configs[cfg.ID].DefaultModelID != m.ID {
		t.Fatal("default not saved")
	}
	missing.SupportsVisionSource = llm.SourceCatalog
	if _, err = svc.RefreshModels(ctx, cfg.ID, 1); err == nil {
		t.Fatal("explicit false must override preset and trigger default guard")
	}
	for _, id := range []string{"gpt-6.3-astral", "gpt-image-2", "text-embedding-3", "custom"} {
		if _, ok := lookupPreset(id); ok {
			t.Fatalf("unexpected alias %q", id)
		}
	}
}

func TestProbeConfirmationAndPrecedence(t *testing.T) {
	svc, repo, client, _, _ := newTestService(t)
	ctx := context.Background()
	cfg, err := svc.CreateConfig(ctx, validCreate(), 1)
	if err != nil {
		t.Fatal(err)
	}
	client.models = []RemoteModel{{ID: "custom"}}
	rows, err := svc.RefreshModels(ctx, cfg.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	id := rows[0].ID
	off := false
	if _, err = svc.UpdateModel(ctx, cfg.ID, id, ModelPatch{SupportsReasoning: &off}, 1); err != nil {
		t.Fatal(err)
	}
	chat := &fakeChatGateway{response: ChatResponse{Content: "OK", ToolCalls: []ToolCall{{Name: "verify_number", Arguments: `{"number":37}`}}, Usage: map[string]int{"reasoning_tokens": 15}}}
	svc.chat = chat
	if _, err = svc.ProbeModel(ctx, cfg.ID, id+10, 1); err == nil || chat.callCount() != 0 {
		t.Fatal("probe accepted wrong model")
	}
	result, err := svc.ProbeModel(ctx, cfg.ID, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	c := result.Model.EffectiveCapabilities()
	if chat.callCount() != 3 || result.Checks["vision"] != "inconclusive" || c.SupportsVision || !c.SupportsTools || c.SupportsToolsSource != llm.SourceProbe || result.Checks["reasoning"] != "verified" || c.SupportsReasoning || c.SupportsReasoningSource != llm.SourceManual {
		t.Fatalf("checks %v, caps %+v", result.Checks, c)
	}
	if chat.calls[0].req.Model != "custom" || len(chat.calls[0].req.Messages[0].Images) != 1 || chat.calls[0].cfg.MaxRetries != 0 {
		t.Fatal("unexpected probe payload")
	}
	chat.err = errors.New("private upstream error")
	result, err = svc.ProbeModel(ctx, cfg.ID, id, 1)
	if err != nil || result.Checks["tools"] != "error" {
		t.Fatalf("probe: %+v %v", result, err)
	}
	if _, err = svc.RefreshModels(ctx, cfg.ID, 1); err != nil {
		t.Fatal(err)
	}
	if !repo.models[id].SupportsTools || repo.models[id].Capabilities.SupportsToolsSource != llm.SourceProbe {
		t.Fatal("lost probed value on refresh")
	}
}
