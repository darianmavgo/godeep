package ai

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	AnthropicAPIVersion = "2023-06-01"
	AnthropicOAuthBeta  = "oauth-2025-04-20"
)

func anthropicURL(req Request) string {
	base := strings.TrimRight(req.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL(ProviderClaude)
	}
	return base + "/v1/messages"
}

func anthropicHeaders(h http.Header, cred Credential, stream bool) {
	h.Set("Content-Type", "application/json")
	if stream {
		h.Set("Accept", "text/event-stream")
	} else {
		h.Set("Accept", "application/json")
	}
	h.Set("User-Agent", "godeep-ai")
	h.Set("anthropic-version", AnthropicAPIVersion)
	if cred.Kind == "oauth" {
		h.Set("anthropic-beta", AnthropicOAuthBeta)
		h.Set("Authorization", "Bearer "+cred.Token)
	} else if cred.Token != "" {
		h.Set("x-api-key", cred.Token)
	}
}

func buildAnthropicRequest(req Request) ([]byte, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	type msgTurn struct {
		Role    string `json:"role"`
		Content []any  `json:"content"`
	}
	var turns []msgTurn
	appendTurn := func(role string, blocks []any) {
		if len(blocks) == 0 {
			return
		}
		if len(turns) > 0 && turns[len(turns)-1].Role == role {
			turns[len(turns)-1].Content = append(turns[len(turns)-1].Content, blocks...)
			return
		}
		turns = append(turns, msgTurn{Role: role, Content: blocks})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleUser:
			if m.Text != "" {
				appendTurn("user", []any{map[string]any{"type": "text", "text": m.Text}})
			}
		case RoleAssistant:
			var blocks []any
			if m.Text != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Text})
			}
			for i, tc := range m.ToolCalls {
				id := tc.ID
				if id == "" {
					id = fmt.Sprintf("toolu_%d", i+1)
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    id,
					"name":  tc.Name,
					"input": jsonObjectOrEmpty(tc.Arguments),
				})
			}
			appendTurn("assistant", blocks)
		case RoleTool:
			var blocks []any
			for i, tr := range m.ToolResults {
				id := tr.ToolCallID
				if id == "" {
					id = fmt.Sprintf("toolu_%d", i+1)
				}
				b := map[string]any{
					"type":        "tool_result",
					"tool_use_id": id,
					"content":     tr.Content,
				}
				if tr.IsError {
					b["is_error"] = true
				}
				blocks = append(blocks, b)
			}
			appendTurn("user", blocks)
		}
	}

	payload := map[string]any{
		"model":      req.Model,
		"max_tokens": maxTokens,
		"messages":   turns,
		"stream":     req.Stream,
	}
	if req.System != "" {
		payload["system"] = req.System
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			schema := t.Parameters
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"name":         t.Name,
				"description":  t.Description,
				"input_schema": schema,
			})
		}
		payload["tools"] = tools
	}
	return json.Marshal(payload)
}

// ParseAnthropicResponse parses a non-streaming Anthropic Messages response or error.
func ParseAnthropicResponse(body []byte, status int, hdr http.Header) (Response, error) {
	var resp struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return Response{}, &APIError{
			Provider:   ProviderClaude,
			StatusCode: status,
			Message:    Clip(body, 500),
		}
	}
	if status < 200 || status >= 300 {
		errType, msg := anthropicErrDetail(resp.Error)
		if msg == "" {
			msg = Clip(body, 500)
		}
		if status == 429 && hdr != nil {
			if hdr.Get("anthropic-ratelimit-unified-7d-status") == "rejected" {
				msg += " (weekly limit reached)"
			}
			if ra := hdr.Get("retry-after"); ra != "" {
				msg += "; retry after " + ra + "s"
			}
		}
		return Response{}, &APIError{
			Provider:   ProviderClaude,
			StatusCode: status,
			Type:       errType,
			Message:    msg,
		}
	}
	out := Response{
		StopReason: resp.StopReason,
		Usage: Usage{
			InputTokens:  resp.Usage.InputTokens,
			OutputTokens: resp.Usage.OutputTokens,
		},
	}
	var b strings.Builder
	for _, c := range resp.Content {
		switch c.Type {
		case "text":
			b.WriteString(c.Text)
		case "tool_use":
			out.ToolCalls = append(out.ToolCalls, ToolCall{
				ID:        c.ID,
				Name:      c.Name,
				Arguments: rawJSONOrEmpty(c.Input),
			})
		}
	}
	out.Text = b.String()
	return out, nil
}

// ParseAnthropicSSE parses an Anthropic Messages SSE stream, emitting Events as deltas arrive.
func ParseAnthropicSSE(r io.Reader, onEvent func(Event)) (Response, error) {
	emit := func(ev Event) {
		if onEvent != nil {
			onEvent(ev)
		}
	}
	type blockState struct {
		kind  string
		id    string
		name  string
		input strings.Builder
	}
	blocks := map[int]*blockState{}
	var out Response
	var text strings.Builder

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var eventName string
	var dataBuf strings.Builder
	handleFrame := func() error {
		if dataBuf.Len() == 0 {
			eventName = ""
			return nil
		}
		raw := dataBuf.String()
		dataBuf.Reset()
		evName := eventName
		eventName = ""

		var pkt struct {
			Type         string `json:"type"`
			Index        int    `json:"index"`
			ContentBlock struct {
				Type  string          `json:"type"`
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			} `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Message struct {
				Usage struct {
					InputTokens  int64 `json:"input_tokens"`
					OutputTokens int64 `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Usage struct {
				InputTokens  int64 `json:"input_tokens"`
				OutputTokens int64 `json:"output_tokens"`
			} `json:"usage"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(raw), &pkt); err != nil {
			return fmt.Errorf("claude: bad stream frame: %w", err)
		}
		if pkt.Type != "" {
			evName = pkt.Type
		}
		switch evName {
		case "message_start":
			if pkt.Message.Usage.InputTokens > 0 {
				out.Usage.InputTokens = pkt.Message.Usage.InputTokens
			}
			if pkt.Message.Usage.OutputTokens > 0 {
				out.Usage.OutputTokens = pkt.Message.Usage.OutputTokens
			}
		case "content_block_start":
			bs := &blockState{
				kind: pkt.ContentBlock.Type,
				id:   pkt.ContentBlock.ID,
				name: pkt.ContentBlock.Name,
			}
			if s := strings.TrimSpace(string(pkt.ContentBlock.Input)); s != "" && s != "{}" {
				bs.input.WriteString(s)
			}
			blocks[pkt.Index] = bs
		case "content_block_delta":
			switch pkt.Delta.Type {
			case "text_delta":
				if pkt.Delta.Text != "" {
					text.WriteString(pkt.Delta.Text)
					emit(Event{Kind: EventText, Text: pkt.Delta.Text})
				}
			case "input_json_delta":
				if bs := blocks[pkt.Index]; bs != nil {
					bs.input.WriteString(pkt.Delta.PartialJSON)
				}
			}
		case "content_block_stop":
			if bs := blocks[pkt.Index]; bs != nil && bs.kind == "tool_use" {
				tc := ToolCall{
					ID:        bs.id,
					Name:      bs.name,
					Arguments: rawJSONOrEmpty(json.RawMessage(bs.input.String())),
				}
				out.ToolCalls = append(out.ToolCalls, tc)
				emit(Event{Kind: EventToolCall, ToolCall: tc})
			}
		case "message_delta":
			if pkt.Delta.StopReason != "" {
				out.StopReason = pkt.Delta.StopReason
			}
			if pkt.Usage.InputTokens > 0 {
				out.Usage.InputTokens = pkt.Usage.InputTokens
			}
			if pkt.Usage.OutputTokens > 0 {
				out.Usage.OutputTokens = pkt.Usage.OutputTokens
			}
		case "error":
			msg := anthropicErrMessage(pkt.Error)
			if msg == "" {
				msg = raw
			}
			err := fmt.Errorf("claude: stream error: %s", msg)
			emit(Event{Kind: EventError, Err: err})
			return err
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
		if v, ok := strings.CutPrefix(line, "event:"); ok {
			eventName = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(line, "data:"); ok {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(strings.TrimPrefix(v, " "))
		}
	}
	if err := sc.Err(); err != nil {
		return out, fmt.Errorf("claude: stream read: %w", err)
	}
	if err := handleFrame(); err != nil {
		return out, err
	}
	out.Text = text.String()
	emit(Event{Kind: EventDone, StopReason: out.StopReason, Usage: out.Usage})
	return out, nil
}

func anthropicErrMessage(raw json.RawMessage) string {
	typ, msg := anthropicErrDetail(raw)
	if typ != "" && (msg == "" || strings.EqualFold(msg, "error")) {
		if msg == "" {
			return typ
		}
		return typ + ": " + msg
	}
	return msg
}

func anthropicErrDetail(raw json.RawMessage) (errType, msg string) {
	var obj struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &obj) == nil && (obj.Message != "" || obj.Type != "") {
		return obj.Type, obj.Message
	}
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return "", ""
	}
	return "", s
}
