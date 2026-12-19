package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseProviderAndDefaults(t *testing.T) {
	cases := []struct {
		in   string
		want Provider
	}{
		{"claude", ProviderClaude},
		{"anthropic", ProviderClaude},
		{"grok", ProviderGrok},
		{"xai", ProviderGrok},
		{"antigravity", ProviderAntigravity},
		{"agy", ProviderAntigravity},
		{"gemini", ProviderAntigravity},
		{"google", ProviderAntigravity},
	}
	for _, tc := range cases {
		got, err := ParseProvider(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("ParseProvider(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	if _, err := ParseProvider("unknown"); err == nil {
		t.Fatal("expected error for unknown provider")
	}
	for _, p := range AllProviders() {
		if DefaultModel(p) == "" || DefaultBaseURL(p) == "" || DisplayName(p) == "" {
			t.Fatalf("missing default for %q", p)
		}
	}
}

func TestBuildRequestsCrossProviderHistory(t *testing.T) {
	history := []Message{
		{Role: RoleUser, Text: "inspect ram:/a.txt"},
		{Role: RoleAssistant, Text: "Checking.", ToolCalls: []ToolCall{
			{ID: "call_1", Name: "read_file", Arguments: json.RawMessage(`{"path":"ram:/a.txt"}`)},
		}},
		{Role: RoleTool, ToolResults: []ToolResult{
			{ToolCallID: "call_1", Name: "read_file", Content: "hello"},
		}},
		{Role: RoleUser, Text: "now summarize"},
	}
	tools := []ToolDef{{
		Name:        "read_file",
		Description: "read a file",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}},
	}}

	// Anthropic merges consecutive tool+user messages into one user turn.
	ab, err := buildAnthropicRequest(Request{
		Provider: ProviderClaude, Model: "claude-sonnet-5", System: "sys",
		Messages: history, Tools: tools, Stream: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var aPayload map[string]any
	if err := json.Unmarshal(ab, &aPayload); err != nil {
		t.Fatal(err)
	}
	aMsgs := aPayload["messages"].([]any)
	if len(aMsgs) != 3 {
		t.Fatalf("anthropic messages count = %d (want 3 merged turns): %s", len(aMsgs), ab)
	}

	// OpenAI emits explicit system + tool role messages.
	ob, err := buildOpenAIRequest(Request{
		Provider: ProviderGrok, Model: "grok-4", System: "sys",
		Messages: history, Tools: tools, Stream: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var oPayload map[string]any
	if err := json.Unmarshal(ob, &oPayload); err != nil {
		t.Fatal(err)
	}
	oMsgs := oPayload["messages"].([]any)
	if len(oMsgs) != 5 {
		t.Fatalf("openai messages count = %d (want 5): %s", len(oMsgs), ob)
	}

	// Gemini merges tool functionResponse + trailing user turn into one user content.
	gb, err := buildGeminiRequest(Request{
		Provider: ProviderAntigravity, Model: "gemini-2.5-pro", System: "sys",
		Messages: history, Tools: tools, Stream: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var gPayload map[string]any
	if err := json.Unmarshal(gb, &gPayload); err != nil {
		t.Fatal(err)
	}
	gContents := gPayload["contents"].([]any)
	if len(gContents) != 3 {
		t.Fatalf("gemini contents count = %d (want 3): %s", len(gContents), gb)
	}
}

func TestStreamAllProvidersOverLoopbackHTTP(t *testing.T) {
	type captured struct {
		path   string
		header http.Header
		body   string
	}
	gotReq := make(chan captured, 4)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotReq <- captured{path: r.URL.RequestURI(), header: r.Header.Clone(), body: string(b)}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		switch {
		case r.URL.Path == "/v1/messages":
			fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":12}}}\n\n")
			fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi \"}}\n\n")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"GoDeep\"}}\n\n")
			fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
			fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"read_file\"}}\n\n")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\"}}\n\n")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\\\"ram:/x\\\"}\"}}\n\n")
			fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}\n\n")
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":9}}\n\n")
		case r.URL.Path == "/v1/chat/completions":
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hi \"}}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Grok\",\"tool_calls\":[{\"index\":0,\"id\":\"call_g1\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"finish_reason\":\"tool_calls\",\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"ram:/x\\\"}\"}}]}}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":8}}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		case strings.Contains(r.URL.Path, ":streamGenerateContent"):
			fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Hi \"}]}}]}\n\n")
			fmt.Fprint(w, "data: {\"candidates\":[{\"finishReason\":\"STOP\",\"content\":{\"parts\":[{\"text\":\"Gemini\"},{\"functionCall\":{\"name\":\"read_file\",\"args\":{\"path\":\"ram:/x\"}}}]}}],\"usageMetadata\":{\"promptTokenCount\":7,\"candidatesTokenCount\":5}}\n\n")
		default:
			http.Error(w, "not found", 404)
		}
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	cl := &Client{HTTP: srv.Client()}
	ctx := context.Background()

	// 1. Claude with API key (verifies x-api-key + anthropic-version headers)
	var text strings.Builder
	var events []Event
	resp, err := cl.Stream(ctx, Request{
		Provider: ProviderClaude, Model: "claude-sonnet-5", BaseURL: srv.URL,
		Messages: []Message{{Role: RoleUser, Text: "hi"}},
	}, Credential{Kind: "api_key", Token: "sk-ant-api-key-secret"}, func(ev Event) {
		events = append(events, ev)
		if ev.Kind == EventText {
			text.WriteString(ev.Text)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "Hi GoDeep" || text.String() != "Hi GoDeep" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "read_file" {
		t.Fatalf("claude resp = %+v", resp)
	}
	c := <-gotReq
	if c.header.Get("x-api-key") != "sk-ant-api-key-secret" || c.header.Get("anthropic-version") != AnthropicAPIVersion {
		t.Fatalf("claude headers = %+v", c.header)
	}

	// 2. Grok with Bearer API key
	text.Reset()
	resp, err = cl.Stream(ctx, Request{
		Provider: ProviderGrok, Model: "grok-4", BaseURL: srv.URL,
		Messages: []Message{{Role: RoleUser, Text: "hi"}},
	}, Credential{Kind: "api_key", Token: "xai-secret-token"}, func(ev Event) {
		if ev.Kind == EventText {
			text.WriteString(ev.Text)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "Hi Grok" || text.String() != "Hi Grok" || len(resp.ToolCalls) != 1 || string(resp.ToolCalls[0].Arguments) != `{"path":"ram:/x"}` {
		t.Fatalf("grok resp = %+v", resp)
	}
	c = <-gotReq
	if c.header.Get("Authorization") != "Bearer xai-secret-token" {
		t.Fatalf("grok headers = %+v", c.header)
	}

	// 3. Antigravity with Google API key
	text.Reset()
	resp, err = cl.Stream(ctx, Request{
		Provider: ProviderAntigravity, Model: "gemini-2.5-pro", BaseURL: srv.URL,
		Messages: []Message{{Role: RoleUser, Text: "hi"}},
	}, Credential{Kind: "api_key", Token: "AIzaSecretToken"}, func(ev Event) {
		if ev.Kind == EventText {
			text.WriteString(ev.Text)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "Hi Gemini" || text.String() != "Hi Gemini" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "read_file" {
		t.Fatalf("antigravity resp = %+v", resp)
	}
	c = <-gotReq
	if c.header.Get("x-goog-api-key") != "AIzaSecretToken" {
		t.Fatalf("antigravity headers = %+v", c.header)
	}
}

func TestStreamCancelAndErrorRedaction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/err" || strings.HasPrefix(r.URL.Path, "/v1/") {
			if r.Header.Get("x-api-key") == "secret-key-12345" {
				http.Error(w, `{"error":{"message":"invalid secret-key-12345"}}`, http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"chunk1\"}}\n\n")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
		}
	}))
	defer srv.Close()

	cl := &Client{HTTP: srv.Client()}
	_, err := cl.Stream(context.Background(), Request{
		Provider: ProviderClaude, Model: "claude-sonnet-5", BaseURL: srv.URL,
		Messages: []Message{{Role: RoleUser, Text: "hi"}},
	}, Credential{Kind: "api_key", Token: "secret-key-12345"}, nil)
	if err == nil || strings.Contains(err.Error(), "secret-key-12345") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("expected redacted error, got: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err = cl.Stream(ctx, Request{
		Provider: ProviderClaude, Model: "claude-sonnet-5", BaseURL: srv.URL,
		Messages: []Message{{Role: RoleUser, Text: "hi"}},
	}, Credential{Kind: "api_key", Token: "other-token-999"}, func(ev Event) {
		if ev.Kind == EventText {
			cancel()
		}
	})
	if err == nil {
		t.Fatal("expected cancellation error")
	}
}

func TestAnthropicAPIErrorAndOAuthDefault(t *testing.T) {
	if got := DefaultOAuthModel(ProviderClaude); got == "" || got == DefaultModel(ProviderClaude) {
		t.Fatalf("DefaultOAuthModel(claude) = %q, want distinct OAuth-compatible model", got)
	}
	_, err := ParseAnthropicResponse(
		[]byte(`{"type":"error","error":{"type":"rate_limit_error","message":"Error"}}`),
		http.StatusTooManyRequests,
		nil,
	)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if apiErr.StatusCode != 429 || apiErr.Type != "rate_limit_error" {
		t.Fatalf("apiErr = %+v", apiErr)
	}
	if !strings.Contains(err.Error(), "rate_limit_error") {
		t.Fatalf("error string %q should include error type", err.Error())
	}
	redacted := redactCredErr(err, Credential{Kind: "oauth", Token: "secret-oauth-token-123"})
	var rAPI *APIError
	if !errors.As(redacted, &rAPI) || rAPI.StatusCode != 429 {
		t.Fatalf("redactCredErr did not preserve *APIError: %T %v", redacted, redacted)
	}
}

func TestGeminiThoughtSignatureAndAPIError(t *testing.T) {
	// 1. Thought parts are hidden from visible text; thoughtSignature is preserved on tool calls.
	sse := strings.Join([]string{
		`data: {"candidates":[{"content":{"parts":[{"text":"internal reasoning","thought":true}]}}]}`,
		``,
		`data: {"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"Done."},{"functionCall":{"name":"read_file","args":{"path":"/proc/version"}},"thoughtSignature":"sig-abc-123"}]}}]}`,
		``,
	}, "\n")
	var streamed strings.Builder
	resp, err := ParseGeminiSSE(strings.NewReader(sse), func(ev Event) {
		if ev.Kind == EventText {
			streamed.WriteString(ev.Text)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "Done." || streamed.String() != "Done." {
		t.Fatalf("gemini text = %q / streamed = %q, want %q", resp.Text, streamed.String(), "Done.")
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ThoughtSignature != "sig-abc-123" {
		t.Fatalf("gemini tool calls = %+v", resp.ToolCalls)
	}

	// 2. buildGeminiRequest echoes thoughtSignature on multi-turn functionCall parts.
	reqBody, err := buildGeminiRequest(Request{
		Provider: ProviderAntigravity,
		Model:    "gemini-2.5-pro",
		Messages: []Message{
			{Role: RoleUser, Text: "version?"},
			{Role: RoleAssistant, ToolCalls: resp.ToolCalls},
			{Role: RoleTool, ToolResults: []ToolResult{{ToolCallID: "call_1", Name: "read_file", Content: "godeep 0.1.0"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reqBody), `"thoughtSignature":"sig-abc-123"`) {
		t.Fatalf("request missing thoughtSignature: %s", reqBody)
	}

	// 3. Gemini HTTP errors decode as typed *APIError.
	_, err = ParseGeminiResponse([]byte(`{"error":{"code":401,"message":"API key not valid","status":"UNAUTHENTICATED"}}`), http.StatusUnauthorized)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 401 || apiErr.Type != "UNAUTHENTICATED" {
		t.Fatalf("gemini error = %T %v", err, err)
	}

	// 4. ParseGeminiModels filters to generateContent-capable models and strips prefix.
	models, err := ParseGeminiModels([]byte(`{"models":[
		{"name":"models/gemini-2.5-pro","supportedGenerationMethods":["generateContent","countTokens"]},
		{"name":"models/text-embedding-004","supportedGenerationMethods":["embedContent"]},
		{"name":"models/gemini-2.5-flash","supportedGenerationMethods":["generateContent"]}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(models, ",") != "gemini-2.5-pro,gemini-2.5-flash" {
		t.Fatalf("models = %v", models)
	}

	// 5. OAuth quota project header & fallback model.
	h := http.Header{}
	geminiHeaders(h, Credential{Kind: "oauth", Token: "ya29.tok", QuotaProject: "my-gcp-proj"}, true)
	if h.Get("Authorization") != "Bearer ya29.tok" || h.Get("x-goog-user-project") != "my-gcp-proj" {
		t.Fatalf("gemini oauth headers = %+v", h)
	}
	if got := DefaultFallbackModel(ProviderAntigravity); got != "gemini-2.5-flash" {
		t.Fatalf("DefaultFallbackModel(antigravity) = %q", got)
	}
}
