// Package ai implements unified streaming and tool-calling clients for
// Claude (Anthropic), Grok (xAI), and Antigravity/Gemini (Google) on godeep.
package ai

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Provider identifies a supported AI model backend.
type Provider string

const (
	ProviderClaude      Provider = "claude"
	ProviderGrok        Provider = "grok"
	ProviderAntigravity Provider = "antigravity"
)

// AllProviders returns the supported providers in display order.
func AllProviders() []Provider {
	return []Provider{ProviderClaude, ProviderGrok, ProviderAntigravity}
}

// ParseProvider normalizes a provider name or alias ("agy", "gemini" -> "antigravity").
func ParseProvider(name string) (Provider, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "claude", "anthropic":
		return ProviderClaude, nil
	case "grok", "xai":
		return ProviderGrok, nil
	case "antigravity", "agy", "gemini", "google":
		return ProviderAntigravity, nil
	default:
		return "", fmt.Errorf("unknown provider %q (want claude, grok, or antigravity/agy)", name)
	}
}

// DisplayName returns the human-readable name for p.
func DisplayName(p Provider) string {
	switch p {
	case ProviderClaude:
		return "Claude"
	case ProviderGrok:
		return "Grok"
	case ProviderAntigravity:
		return "Antigravity"
	default:
		return string(p)
	}
}

// DefaultModel returns the default model identifier for p.
func DefaultModel(p Provider) string {
	switch p {
	case ProviderClaude:
		return "claude-sonnet-5"
	case ProviderGrok:
		return "grok-4"
	case ProviderAntigravity:
		return "gemini-flash-lite-latest"
	default:
		return ""
	}
}

// DefaultOAuthModel returns the default model when authenticating with an OAuth
// subscription token. Anthropic's bare OAuth endpoint rejects newer Sonnet/Opus
// models with HTTP 429 while allowing claude-haiku-4-5-20251001.
func DefaultOAuthModel(p Provider) string {
	if p == ProviderClaude {
		return "claude-haiku-4-5-20251001"
	}
	return DefaultModel(p)
}

// DefaultFallbackModel returns a lighter model to retry once on HTTP 429
// rate-limit errors when no output has been streamed yet.
func DefaultFallbackModel(p Provider) string {
	switch p {
	case ProviderClaude:
		return DefaultOAuthModel(p)
	case ProviderAntigravity:
		return "gemini-3.8-flash"
	default:
		return ""
	}
}

// APIError is an HTTP error returned by a model provider API.
type APIError struct {
	Provider   Provider
	StatusCode int
	Type       string
	Message    string
}

func (e *APIError) Error() string {
	msg := e.Message
	if e.Type != "" && (msg == "" || strings.EqualFold(msg, "error")) {
		if msg == "" {
			msg = e.Type
		} else {
			msg = e.Type + ": " + msg
		}
	}
	return fmt.Sprintf("%s: HTTP %d: %s", e.Provider, e.StatusCode, msg)
}

// DefaultBaseURL returns the default API origin for p.
func DefaultBaseURL(p Provider) string {
	switch p {
	case ProviderClaude:
		return "https://api.anthropic.com"
	case ProviderGrok:
		return "https://api.x.ai"
	case ProviderAntigravity:
		return "https://generativelanguage.googleapis.com"
	default:
		return ""
	}
}

// Role identifies the speaker of a Message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ToolCall is a model-requested invocation of a declared tool.
type ToolCall struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Arguments        json.RawMessage `json:"arguments"`
	ThoughtSignature string          `json:"thought_signature,omitempty"`
}

// ToolResult is the output returned to the model for one ToolCall.
type ToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	IsError    bool   `json:"is_error,omitempty"`
}

// Message is one turn in a provider-independent conversation history.
type Message struct {
	Role        Role         `json:"role"`
	Text        string       `json:"text,omitempty"`
	ToolCalls   []ToolCall   `json:"tool_calls,omitempty"`
	ToolResults []ToolResult `json:"tool_results,omitempty"`
}

// ToolDef describes a callable tool using JSON Schema parameters.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Usage holds token counts reported by a provider.
type Usage struct {
	InputTokens  int64 `json:"input_tokens,omitempty"`
	OutputTokens int64 `json:"output_tokens,omitempty"`
}

// Request is a single provider-agnostic completion or streaming call.
type Request struct {
	Provider  Provider  `json:"provider"`
	Model     string    `json:"model"`
	BaseURL   string    `json:"base_url,omitempty"`
	System    string    `json:"system,omitempty"`
	Messages  []Message `json:"messages"`
	Tools     []ToolDef `json:"tools,omitempty"`
	MaxTokens int       `json:"max_tokens,omitempty"`
	Stream    bool      `json:"stream,omitempty"`
}

// EventKind identifies a streaming delta or completion event.
type EventKind int

const (
	EventText EventKind = iota
	EventToolCall
	EventDone
	EventError
)

// Event is emitted while streaming a model response.
type Event struct {
	Kind       EventKind
	Text       string
	ToolCall   ToolCall
	StopReason string
	Usage      Usage
	Err        error
}

// Response is the full accumulated result of a Complete or Stream call.
type Response struct {
	Text       string
	ToolCalls  []ToolCall
	StopReason string
	Usage      Usage
}

// Credential holds an API key or OAuth bearer token plus any extra secrets
// that must always be redacted from returned errors.
type Credential struct {
	Kind         string   // "oauth" or "api_key"
	Token        string
	QuotaProject string   // optional GCP quota project sent as x-goog-user-project
	Secrets      []string
}

// Session is a persistent multi-turn conversation stored in godeep.db.
type Session struct {
	ID        string    `json:"id"`
	Provider  Provider  `json:"provider"`
	Model     string    `json:"model"`
	Title     string    `json:"title"`
	Cwd       string    `json:"cwd"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Messages  []Message `json:"messages"`
}

// SetTitleFromFirstUser sets Title from the first user message if empty.
func (s *Session) SetTitleFromFirstUser() {
	if s.Title != "" {
		return
	}
	for _, m := range s.Messages {
		if m.Role != RoleUser {
			continue
		}
		line := strings.Join(strings.Fields(m.Text), " ")
		if line == "" {
			continue
		}
		runes := []rune(line)
		if len(runes) > 60 {
			line = string(runes[:57]) + "..."
		}
		s.Title = line
		return
	}
}

// Redact replaces every secret longer than 6 bytes in s with "[redacted]".
func Redact(s string, secrets ...string) string {
	for _, sec := range secrets {
		if len(sec) > 6 {
			s = strings.ReplaceAll(s, sec, "[redacted]")
		}
	}
	return s
}

// Clip returns up to maxLen bytes of b as a string.
func Clip(b []byte, maxLen int) string {
	if maxLen <= 0 {
		maxLen = 500
	}
	s := string(b)
	if len(s) > maxLen {
		return s[:maxLen]
	}
	return s
}

func jsonObjectOrEmpty(raw json.RawMessage) any {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return map[string]any{}
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && obj != nil {
		return obj
	}
	return map[string]any{}
}

func rawJSONOrEmpty(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(trimmed)
}
