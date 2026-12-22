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
	"strings"
	"time"

	_ "golang.org/x/crypto/x509roots/fallback"
)

// GoogleTokenURL is the default OAuth 2.0 token refresh endpoint for Google/Gemini.
const GoogleTokenURL = "https://oauth2.googleapis.com/token"

// Client dispatches requests to Claude, Grok, or Antigravity over HTTP/SSE.
type Client struct {
	HTTP *http.Client
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// Complete sends a non-streaming request and returns the full Response.
func (c *Client) Complete(ctx context.Context, req Request, cred Credential) (Response, error) {
	req.Stream = false
	return c.do(ctx, req, cred, nil)
}

// Stream sends a streaming SSE request, calling onEvent as deltas arrive.
func (c *Client) Stream(ctx context.Context, req Request, cred Credential, onEvent func(Event)) (Response, error) {
	req.Stream = true
	return c.do(ctx, req, cred, onEvent)
}

func (c *Client) do(ctx context.Context, req Request, cred Credential, onEvent func(Event)) (Response, error) {
	if req.Model == "" {
		req.Model = DefaultModel(req.Provider)
	}
	var (
		targetURL string
		body      []byte
		err       error
	)
	switch req.Provider {
	case ProviderClaude:
		targetURL = anthropicURL(req)
		body, err = buildAnthropicRequest(req)
	case ProviderGrok:
		targetURL = openAIURL(req)
		body, err = buildOpenAIRequest(req)
	case ProviderAntigravity:
		targetURL = geminiURL(req)
		body, err = buildGeminiRequest(req)
	default:
		return Response{}, fmt.Errorf("ai: unsupported provider %q", req.Provider)
	}
	if err != nil {
		return Response{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	switch req.Provider {
	case ProviderClaude:
		anthropicHeaders(httpReq.Header, cred, req.Stream)
	case ProviderGrok:
		openAIHeaders(httpReq.Header, cred, req.Stream)
	case ProviderAntigravity:
		geminiHeaders(httpReq.Header, cred, req.Stream)
	}

	resp, err := c.httpClient().Do(httpReq)
	if err != nil {
		return Response{}, redactCredErr(err, cred)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !req.Stream {
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if rerr != nil {
			return Response{}, redactCredErr(rerr, cred)
		}
		var out Response
		switch req.Provider {
		case ProviderClaude:
			out, err = ParseAnthropicResponse(raw, resp.StatusCode, resp.Header)
		case ProviderGrok:
			out, err = ParseOpenAIResponse(raw, resp.StatusCode)
		case ProviderAntigravity:
			out, err = ParseGeminiResponse(raw, resp.StatusCode)
		}
		if err != nil {
			return Response{}, redactCredErr(err, cred)
		}
		if req.Stream && onEvent != nil {
			if out.Text != "" {
				onEvent(Event{Kind: EventText, Text: out.Text})
			}
			for _, tc := range out.ToolCalls {
				onEvent(Event{Kind: EventToolCall, ToolCall: tc})
			}
			onEvent(Event{Kind: EventDone, StopReason: out.StopReason, Usage: out.Usage})
		}
		return out, nil
	}

	var out Response
	switch req.Provider {
	case ProviderClaude:
		out, err = ParseAnthropicSSE(resp.Body, onEvent)
	case ProviderGrok:
		out, err = ParseOpenAISSE(resp.Body, onEvent)
	case ProviderAntigravity:
		out, err = ParseGeminiSSE(resp.Body, onEvent)
	}
	if err != nil {
		return out, redactCredErr(err, cred)
	}
	return out, nil
}

func redactCredErr(err error, cred Credential) error {
	if err == nil {
		return nil
	}
	all := make([]string, 0, len(cred.Secrets)+1)
	if cred.Token != "" {
		all = append(all, cred.Token)
	}
	all = append(all, cred.Secrets...)
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		cp := *apiErr
		cp.Message = Redact(cp.Message, all...)
		cp.Type = Redact(cp.Type, all...)
		return &cp
	}
	return errors.New(Redact(err.Error(), all...))
}

// RefreshGoogleOAuth exchanges a refresh_token in oauth for a fresh access_token.
func RefreshGoogleOAuth(ctx context.Context, httpClient *http.Client, tokenURL string, oauth map[string]any) error {
	return RefreshGoogleOAuthAt(ctx, httpClient, tokenURL, oauth, time.Now())
}

// RefreshGoogleOAuthAt is RefreshGoogleOAuth using now for computing expiry_date.
func RefreshGoogleOAuthAt(ctx context.Context, httpClient *http.Client, tokenURL string, oauth map[string]any, now time.Time) error {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if tokenURL == "" {
		tokenURL = GoogleTokenURL
	}
	if now.IsZero() {
		now = time.Now()
	}
	refreshToken := mapString(oauth, "refresh_token", "refreshToken")
	clientID := mapString(oauth, "client_id", "clientId")
	clientSecret := mapString(oauth, "client_secret", "clientSecret")
	if refreshToken == "" || clientID == "" {
		return errors.New("antigravity: oauth refresh requires refresh_token and client_id")
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", clientID)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return errors.New(Redact(err.Error(), refreshToken, clientSecret))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errors.New(Redact(err.Error(), refreshToken, clientSecret))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("antigravity: token refresh HTTP %d: %s", resp.StatusCode, Redact(Clip(body, 500), refreshToken, clientSecret))
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		return fmt.Errorf("antigravity: token refresh: %w", err)
	}
	access := mapString(got, "access_token", "accessToken")
	if access == "" {
		return fmt.Errorf("antigravity: token refresh: missing access_token: %s", Redact(Clip(body, 500), refreshToken, clientSecret))
	}
	oauth["access_token"] = access
	if nr := mapString(got, "refresh_token", "refreshToken"); nr != "" {
		oauth["refresh_token"] = nr
	}
	if n := mapInt(got, "expires_in", "expiresIn"); n > 0 {
		oauth["expiry_date"] = now.Add(time.Duration(n) * time.Second).UnixMilli()
	} else {
		oauth["expiry_date"] = now.Add(time.Hour).UnixMilli()
	}
	return nil
}

func mapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, _ := m[k].(string); s != "" {
			return s
		}
	}
	return ""
}

func mapInt(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		switch v := m[k].(type) {
		case int64:
			return v
		case int:
			return int64(v)
		case float64:
			return int64(v)
		case json.Number:
			if i, err := v.Int64(); err == nil {
				return i
			}
		}
	}
	return 0
}
