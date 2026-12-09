package ai

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func geminiURL(req Request) string {
	base := strings.TrimRight(req.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL(ProviderAntigravity)
	}
	model := req.Model
	if model == "" {
		model = DefaultModel(ProviderAntigravity)
	}
	model = strings.TrimPrefix(model, "models/")
	if req.Stream {
		return base + "/v1beta/models/" + url.PathEscape(model) + ":streamGenerateContent?alt=sse"
	}
	return base + "/v1beta/models/" + url.PathEscape(model) + ":generateContent"
}

func geminiHeaders(h http.Header, cred Credential, stream bool) {
	h.Set("Content-Type", "application/json")
	if stream {
		h.Set("Accept", "text/event-stream")
	} else {
		h.Set("Accept", "application/json")
	}
	h.Set("User-Agent", "godeep-ai")
	if cred.Kind == "oauth" {
		h.Set("Authorization", "Bearer "+cred.Token)
	} else if cred.Token != "" {
		h.Set("x-goog-api-key", cred.Token)
	}
}

func buildGeminiRequest(req Request) ([]byte, error) {
	type contentTurn struct {
		Role  string `json:"role"`
		Parts []any  `json:"parts"`
	}
	var contents []contentTurn
	appendTurn := func(role string, parts []any) {
		if len(parts) == 0 {
			return
		}
		if len(contents) > 0 && contents[len(contents)-1].Role == role {
			contents[len(contents)-1].Parts = append(contents[len(contents)-1].Parts, parts...)
			return
		}
		contents = append(contents, contentTurn{Role: role, Parts: parts})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleUser:
			if m.Text != "" {
				appendTurn("user", []any{map[string]any{"text": m.Text}})
			}
		case RoleAssistant:
			var parts []any
			if m.Text != "" {
				parts = append(parts, map[string]any{"text": m.Text})
			}
			for _, tc := range m.ToolCalls {
				parts = append(parts, map[string]any{
					"functionCall": map[string]any{
						"name": tc.Name,
						"args": jsonObjectOrEmpty(tc.Arguments),
					},
				})
			}
			appendTurn("model", parts)
		case RoleTool:
			var parts []any
			for _, tr := range m.ToolResults {
				name := tr.Name
				if name == "" {
					name = "tool"
				}
				respObj := map[string]any{"output": tr.Content}
				if tr.IsError {
					respObj["is_error"] = true
				}
				parts = append(parts, map[string]any{
					"functionResponse": map[string]any{
						"name":     name,
						"response": respObj,
					},
				})
			}
			appendTurn("user", parts)
		}
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	payload := map[string]any{
		"contents": contents,
		"generationConfig": map[string]any{
			"maxOutputTokens": maxTokens,
		},
	}
	if req.System != "" {
		payload["systemInstruction"] = map[string]any{
			"parts": []map[string]any{{"text": req.System}},
		}
	}
	if len(req.Tools) > 0 {
		decls := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			decls = append(decls, map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"parameters":  params,
			})
		}
		payload["tools"] = []map[string]any{
			{"functionDeclarations": decls},
		}
	}
	return json.Marshal(payload)
}

type geminiPacket struct {
	Candidates []struct {
		FinishReason string `json:"finishReason"`
		Content      struct {
			Parts []struct {
				Text         string `json:"text"`
				FunctionCall *struct {
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				} `json:"functionCall"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int64 `json:"promptTokenCount"`
		CandidatesTokenCount int64 `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

// ParseGeminiResponse parses a non-streaming Gemini generateContent response.
func ParseGeminiResponse(body []byte, status int) (Response, error) {
	var pkt geminiPacket
	if err := json.Unmarshal(body, &pkt); err != nil {
		return Response{}, fmt.Errorf("antigravity: HTTP %d: %s", status, Clip(body, 500))
	}
	if status < 200 || status >= 300 || pkt.Error != nil {
		msg := Clip(body, 500)
		if pkt.Error != nil && pkt.Error.Message != "" {
			msg = pkt.Error.Message
		}
		return Response{}, fmt.Errorf("antigravity: HTTP %d: %s", status, msg)
	}
	out := Response{
		Usage: Usage{
			InputTokens:  pkt.UsageMetadata.PromptTokenCount,
			OutputTokens: pkt.UsageMetadata.CandidatesTokenCount,
		},
	}
	if len(pkt.Candidates) > 0 {
		cand := pkt.Candidates[0]
		out.StopReason = cand.FinishReason
		var text strings.Builder
		callIdx := 0
		for _, pt := range cand.Content.Parts {
			if pt.Text != "" {
				text.WriteString(pt.Text)
			}
			if pt.FunctionCall != nil {
				callIdx++
				out.ToolCalls = append(out.ToolCalls, ToolCall{
					ID:        fmt.Sprintf("call_%d", callIdx),
					Name:      pt.FunctionCall.Name,
					Arguments: rawJSONOrEmpty(pt.FunctionCall.Args),
				})
			}
		}
		out.Text = text.String()
	}
	return out, nil
}

// ParseGeminiSSE parses a Gemini streamGenerateContent?alt=sse response stream.
func ParseGeminiSSE(r io.Reader, onEvent func(Event)) (Response, error) {
	emit := func(ev Event) {
		if onEvent != nil {
			onEvent(ev)
		}
	}
	var out Response
	var text strings.Builder
	callIdx := 0

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var dataBuf strings.Builder
	handleFrame := func() error {
		if dataBuf.Len() == 0 {
			return nil
		}
		raw := strings.TrimSpace(dataBuf.String())
		dataBuf.Reset()
		if raw == "" || raw == "[DONE]" {
			return nil
		}
		var pkt geminiPacket
		if err := json.Unmarshal([]byte(raw), &pkt); err != nil {
			return fmt.Errorf("antigravity: bad stream frame: %w", err)
		}
		if pkt.Error != nil {
			msg := pkt.Error.Message
			if msg == "" {
				msg = raw
			}
			err := fmt.Errorf("antigravity: stream error: %s", msg)
			emit(Event{Kind: EventError, Err: err})
			return err
		}
		if pkt.UsageMetadata.PromptTokenCount > 0 {
			out.Usage.InputTokens = pkt.UsageMetadata.PromptTokenCount
		}
		if pkt.UsageMetadata.CandidatesTokenCount > 0 {
			out.Usage.OutputTokens = pkt.UsageMetadata.CandidatesTokenCount
		}
		if len(pkt.Candidates) > 0 {
			cand := pkt.Candidates[0]
			if cand.FinishReason != "" {
				out.StopReason = cand.FinishReason
			}
			for _, pt := range cand.Content.Parts {
				if pt.Text != "" {
					text.WriteString(pt.Text)
					emit(Event{Kind: EventText, Text: pt.Text})
				}
				if pt.FunctionCall != nil {
					callIdx++
					tc := ToolCall{
						ID:        fmt.Sprintf("call_%d", callIdx),
						Name:      pt.FunctionCall.Name,
						Arguments: rawJSONOrEmpty(pt.FunctionCall.Args),
					}
					out.ToolCalls = append(out.ToolCalls, tc)
					emit(Event{Kind: EventToolCall, ToolCall: tc})
				}
			}
		}
		return nil
	}

	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			if err := handleFrame(); err != nil {
				return out, err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if v, ok := strings.CutPrefix(line, "data:"); ok {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(strings.TrimPrefix(v, " "))
		}
	}
	if err := sc.Err(); err != nil {
		return out, fmt.Errorf("antigravity: stream read: %w", err)
	}
	if err := handleFrame(); err != nil {
		return out, err
	}
	out.Text = text.String()
	emit(Event{Kind: EventDone, StopReason: out.StopReason, Usage: out.Usage})
	return out, nil
}
