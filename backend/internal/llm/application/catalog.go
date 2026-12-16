package llmapp

import (
	"strings"

	"github.com/EdouardRichard/EzTest/backend/internal/llm/domain"
)

// Conservative hints for gateways returning IDs only. Window is the default
// input budget, not a provider's advertised maximum. Zero leaves it automatic.
type preset struct {
	prefix  string
	window  int
	vision  bool
	efforts string
}

// GPT defaults reference the bundled Codex CLI 0.178.0-alpha.5 catalog.
// No dependency on the user's CLI, local model files, or a remote registry.
var presets = []preset{
	{"gpt-6.3-astra", 272000, true, "low medium high xhigh max ultra persistent"},
	{"gpt-6.2-astra", 272000, true, "low medium high xhigh max ultra"},
	{"gpt-6.2-sol", 500000, true, "low medium high xhigh max ultra"},
	{"gpt-6.1-sol", 500000, true, "low medium high xhigh max ultra"},
	{"gpt-6.1-terra", 500000, true, "low medium high xhigh max ultra"},
	{"gpt-6-astra", 272000, true, "low medium high xhigh max ultra"},
	{"gpt-6-sol", 272000, true, "low medium high xhigh max ultra"},
	{"gpt-6-luna", 272000, true, "low medium high xhigh max"},
	{"gpt-6", 0, true, "low medium high xhigh max"},
	{"gpt-5.6-luna", 272000, true, "low medium high xhigh max"},
	{"gpt-5.6-terra", 272000, true, "low medium high xhigh max ultra"},
	{"gpt-5.6-sol", 272000, true, "low medium high xhigh max ultra"},
	{"gpt-5.6", 0, true, "low medium high xhigh max"},
	{"gpt-5.5", 272000, true, "low medium high xhigh"},
	{"gpt-5.4", 0, true, "low medium high xhigh"},
	{"claude-haiku-4-5", 0, true, ""},
	{"claude-sonnet-4", 0, true, ""},
	{"claude-opus-4", 0, true, ""},
	{"gemini-2.5-pro", 0, true, ""},
	{"gemini-2.5-flash", 0, true, ""},
	{"deepseek-v4-flash", 0, false, "low high max"},
	{"deepseek-v4-pro", 0, false, "low high max"},
	{"deepseek-flash", 0, false, "low high max"},
}

func lookupPreset(name string) (preset, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	var best preset
	for _, p := range presets {
		if len(p.prefix) > len(best.prefix) && (name == p.prefix || strings.HasPrefix(name, p.prefix+"-") || strings.HasPrefix(name, p.prefix+":")) {
			best = p
		}
	}
	return best, best.prefix != ""
}

func resolveCatalog(item RemoteModel) llm.Capabilities {
	c := llm.Capabilities{SupportsToolsSource: llm.SourceCatalog, SupportsVisionSource: llm.SourceCatalog, SupportsReasoningSource: llm.SourceCatalog, SupportsPromptCacheSource: llm.SourceCatalog}
	if item.Metadata != nil {
		c = *item.Metadata
	}
	c.SupportsTools, c.SupportsVision = item.SupportsTools, item.SupportsVision
	c.SupportsReasoning, c.SupportsPromptCache = item.SupportsReasoning, item.SupportsPromptCache
	c.ContextWindow = item.ContextWindow
	if p, ok := lookupPreset(item.ID); ok {
		if c.ContextWindow == 0 && p.window > 0 && item.MaxOutput <= p.window {
			c.ContextWindow = p.window
			c.BuiltinWindow = true
		}
		if c.SupportsVisionSource == llm.SourceUnknown && p.vision {
			c.SupportsVision, c.SupportsVisionSource = true, llm.SourceBuiltin
		}
		if c.SupportsToolsSource == llm.SourceUnknown {
			c.SupportsTools, c.SupportsToolsSource = true, llm.SourceBuiltin
		}
		if c.SupportsReasoningSource == llm.SourceUnknown {
			c.SupportsReasoning, c.SupportsReasoningSource = true, llm.SourceBuiltin
		}
		if c.SupportsReasoning && len(c.ReasoningLevels) == 0 && p.efforts != "" {
			c.ReasoningLevels = strings.Fields(p.efforts)
			c.ReasoningLevelsSource = llm.SourceBuiltin
		}
	}
	return c
}
