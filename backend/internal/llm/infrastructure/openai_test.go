package llminfra_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EdouardRichard/EzTest/backend/internal/llm/domain"
	"github.com/EdouardRichard/EzTest/backend/internal/llm/infrastructure"
)

const testAPIKey = "sk-super-secret"

func openAITestConfig(baseURL string) llm.Config {
	return llm.Config{
		ID:             1,
		Name:           "Test",
		Provider:       llm.ProviderOpenAI,
		Protocol:       llm.ProtocolOpenAI,
		BaseURL:        baseURL,
		APIKey:         testAPIKey,
		Headers:        map[string]string{"X-Org": "team-a"},
		TimeoutSeconds: 60,
		MaxRetries:     2,
		Status:         llm.StatusActive,
	}
}

func TestOpenAIListModels(t *testing.T) {
	var method, path, authorization, org string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		authorization = r.Header.Get("Authorization")
		org = r.Header.Get("X-Org")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[
			{"id":"gpt-4o","context_window":128000,"max_output_tokens":16384,"supports_tools":true,"input_modalities":["text","image"]},
			{"id":"gpt-4o-mini"},
			{"id":"   ","context_window":1}
		]}`)
	}))
	defer server.Close()

	cfg := openAITestConfig(server.URL + "/v1/")
	// An inbound Authorization header must never override the configured key.
	cfg.Headers["authorization"] = "Bearer evil"

	client := llminfra.NewClient()
	models, err := client.ListModels(context.Background(), cfg)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if method != http.MethodGet || path != "/v1/models" {
		t.Fatalf("request = %s %s", method, path)
	}
	if authorization != "Bearer "+testAPIKey {
		t.Fatalf("authorization = %q", authorization)
	}
	if org != "team-a" {
		t.Fatalf("custom header = %q", org)
	}
	if len(models) != 2 {
		t.Fatalf("models = %#v", models)
	}
	if models[0].ID != "gpt-4o" || models[0].ContextWindow != 128000 || models[0].MaxOutput != 16384 {
		t.Fatalf("first model = %#v", models[0])
	}
	if !models[0].SupportsTools || !models[0].SupportsVision {
		t.Fatalf("first model capabilities = %#v", models[0])
	}
	if models[1].ID != "gpt-4o-mini" || models[1].SupportsTools || models[1].SupportsVision {
		t.Fatalf("second model = %#v", models[1])
	}
}

func TestOpenAIListModelsReportsStatusWithoutLeakingKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"upstream failed with `+testAPIKey+`"}}`)
	}))
	defer server.Close()

	_, err := llminfra.NewClient().ListModels(context.Background(), openAITestConfig(server.URL))
	if err == nil {
		t.Fatal("ListModels succeeded on HTTP 500")
	}
	message := err.Error()
	if !strings.Contains(message, "HTTP 500") {
		t.Fatalf("error = %q, want status code", message)
	}
	if strings.Contains(message, testAPIKey) {
		t.Fatalf("api key leaked in error %q", message)
	}
}

func TestOpenAITestSucceedsThroughModels(t *testing.T) {
	chatCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"gpt-4o"}]}`)
		case "/v1/chat/completions":
			chatCalls++
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	result, err := llminfra.NewClient().Test(context.Background(), openAITestConfig(server.URL+"/v1"))
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	if !result.OK || len(result.Models) != 1 || result.Models[0].ID != "gpt-4o" {
		t.Fatalf("result = %#v", result)
	}
	if result.LatencyMS < 0 {
		t.Fatalf("latency = %d", result.LatencyMS)
	}
	if chatCalls != 0 {
		t.Fatalf("chat probe ran although /models succeeded: %d", chatCalls)
	}
}

func TestOpenAITestFallsBackToChatCompletion(t *testing.T) {
	var chatBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"message":"not found"}}`)
		case "/v1/chat/completions":
			if r.Method != http.MethodPost {
				t.Errorf("chat method = %s", r.Method)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer "+testAPIKey {
				t.Errorf("chat authorization = %q", got)
			}
			raw, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(raw, &chatBody); err != nil {
				t.Errorf("decode chat body: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	result, err := llminfra.NewClient().Test(context.Background(), openAITestConfig(server.URL+"/v1"))
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	if !result.OK {
		t.Fatalf("result = %#v", result)
	}
	if len(result.Models) != 0 {
		t.Fatalf("fallback models = %#v", result.Models)
	}
	if model, _ := chatBody["model"].(string); model == "" {
		t.Fatalf("chat probe body = %#v", chatBody)
	}
	if maxTokens, _ := chatBody["max_tokens"].(float64); maxTokens != 1 {
		t.Fatalf("chat probe max_tokens = %#v", chatBody["max_tokens"])
	}
	if stream, _ := chatBody["stream"].(bool); stream {
		t.Fatalf("chat probe must not stream: %#v", chatBody)
	}
	if messages, _ := chatBody["messages"].([]any); len(messages) == 0 {
		t.Fatalf("chat probe messages = %#v", chatBody["messages"])
	}
}

// TestConnectionTestUsesProtocolEndpoint pins the protocol-aware connectivity
// probe: a Responses config must POST /responses with the Responses input
// shape, while chat completions keeps POSTing /chat/completions. The fake
// upstream only answers the expected endpoint, so a chat-only probe fails the
// Responses case.
func TestConnectionTestUsesProtocolEndpoint(t *testing.T) {
	cases := []struct {
		name     string
		protocol string
		wantPath string
		response string
	}{
		{
			name:     "chat completions posts /chat/completions",
			protocol: string(llm.ProtocolOpenAIChatCompletions),
			wantPath: "/v1/chat/completions",
			response: `{"choices":[]}`,
		},
		{
			name:     "responses posts /responses",
			protocol: string(llm.ProtocolOpenAIResponses),
			wantPath: "/v1/responses",
			response: `{"id":"resp_probe","object":"response","status":"completed","output":[]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			var probeBody map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				switch r.URL.Path {
				case "/v1/models":
					w.WriteHeader(http.StatusNotFound)
					_, _ = io.WriteString(w, `{"error":{"message":"not found"}}`)
				case tc.wantPath:
					if r.Method != http.MethodPost {
						t.Errorf("probe method = %s, want POST", r.Method)
					}
					if got := r.Header.Get("Authorization"); got != "Bearer "+testAPIKey {
						t.Errorf("probe authorization = %q", got)
					}
					raw, err := io.ReadAll(r.Body)
					if err != nil {
						t.Errorf("read probe body: %v", err)
					} else if err := json.Unmarshal(raw, &probeBody); err != nil {
						t.Errorf("decode probe body: %v", err)
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, tc.response)
				default:
					t.Errorf("connection test hit %s, want %s", r.URL.Path, tc.wantPath)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			cfg := openAITestConfig(server.URL + "/v1")
			cfg.Protocol = tc.protocol
			result, err := llminfra.NewClient().Test(context.Background(), cfg)
			if err != nil {
				t.Fatalf("Test: %v", err)
			}
			if !result.OK {
				t.Fatalf("result = %#v", result)
			}
			if len(paths) != 2 || paths[0] != "/v1/models" || paths[1] != tc.wantPath {
				t.Fatalf("request paths = %v, want [/v1/models %s]", paths, tc.wantPath)
			}
			if model, _ := probeBody["model"].(string); strings.TrimSpace(model) == "" {
				t.Fatalf("probe body has no model: %#v", probeBody)
			}
			if stream, _ := probeBody["stream"].(bool); stream {
				t.Fatalf("probe must not stream: %#v", probeBody)
			}

			if tc.protocol == string(llm.ProtocolOpenAIResponses) {
				if input, _ := probeBody["input"].([]any); len(input) == 0 {
					t.Fatalf("responses probe input = %#v", probeBody["input"])
				}
				if _, ok := probeBody["messages"]; ok {
					t.Fatalf("responses probe used a chat payload: %#v", probeBody)
				}
				return
			}
			if messages, _ := probeBody["messages"].([]any); len(messages) == 0 {
				t.Fatalf("chat probe messages = %#v", probeBody["messages"])
			}
			if _, ok := probeBody["input"]; ok {
				t.Fatalf("chat probe used a responses payload: %#v", probeBody)
			}
		})
	}
}

func TestOpenAITestFailureDoesNotLeakKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, testAPIKey)
	}))
	defer server.Close()

	result, err := llminfra.NewClient().Test(context.Background(), openAITestConfig(server.URL))
	if err == nil {
		t.Fatal("Test succeeded against a failing upstream")
	}
	if strings.Contains(err.Error(), testAPIKey) {
		t.Fatalf("api key leaked in error %q", err.Error())
	}
	if strings.Contains(result.Error, testAPIKey) {
		t.Fatalf("api key leaked in result %q", result.Error)
	}
	if result.OK {
		t.Fatalf("result = %#v", result)
	}
}

func TestOpenAIClientHonoursTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer server.Close()

	client := llminfra.NewClientWithHTTPClient(&http.Client{Timeout: 40 * time.Millisecond})
	start := time.Now()
	_, err := client.Test(context.Background(), openAITestConfig(server.URL))
	if err == nil {
		t.Fatal("Test did not time out")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}
	if strings.Contains(err.Error(), testAPIKey) {
		t.Fatalf("api key leaked in error %q", err.Error())
	}
}

func TestOpenAIRejectsInvalidBaseURL(t *testing.T) {
	_, err := llminfra.NewClient().ListModels(context.Background(), openAITestConfig("not-a-url"))
	if err == nil {
		t.Fatal("invalid base URL accepted")
	}
}

func TestModelMetadataDistinguishesUnknownAndDenied(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-6.3-astra"},{"slug":"custom","supports_vision":false,"input_modalities":["image"],"capabilities":{"function_calling":true},"supported_reasoning_levels":[{"effort":"ultra"},"high","bad","high"]},{"slug":"third","capabilities":{"input_modalities":["text","image"]}}]}`)
	}))
	defer server.Close()
	rows, err := llminfra.NewClient().ListModels(context.Background(), openAITestConfig(server.URL))
	if err != nil || len(rows) != 3 {
		t.Fatalf("%v %+v", err, rows)
	}
	if rows[0].Metadata.SupportsVisionSource != "unknown" || rows[1].SupportsVision || rows[1].Metadata.SupportsVisionSource != "catalog" || !rows[1].SupportsTools || !rows[1].SupportsReasoning || len(rows[1].Metadata.ReasoningLevels) != 2 || !rows[2].SupportsVision {
		t.Fatalf("unexpected metadata: %+v", rows)
	}
}
