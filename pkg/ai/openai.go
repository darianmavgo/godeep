package ai

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

func openAIURL(req Request) string {
	base := strings.TrimRight(req.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL(req.Provider)
	}
	return base + "/v1/chat/completions"
}

func openAIHeaders(h http.Header, cred Credential, stream bool) {
	h.Set("Content-Type", "application/json")
	if stream {
		h.Set("Accept", "text/event-stream")
	} else {
		h.Set("Accept", "application/json")
	}
	h.Set("User-Agent", "godeep-ai")
	if cred.Token != "" {
		h.Set("Authorization", "Bearer "+cred.Token)
	}
}

func buildOpenAIRequest(req Request) ([]byte, error) {
	var msgs []map[string]any
	if req.System != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": req.System})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleUser:
			msgs = append(msgs, map[string]any{"role": "user", "content": m.Text})
		case RoleAssistant:
			item := map[string]any{"role": "assistant"}
			if m.Text != "" {
				item["content"] = m.Text
			} else if len(m.ToolCalls) == 0 {
				item["content"] = ""
			}
			if len(m.ToolCalls) > 0 {
				tcs := make([]map[string]any, 0, len(m.ToolCalls))
				for i, tc := range m.ToolCalls {
					id := tc.ID
					if id == "" {
						id = fmt.Sprintf("call_%d", i+1)
					}
					tcs = append(tcs, map[string]any{
						"id":   id,
						"type": "function",
						"function": map[string]any{
							"name":      tc.Name,
							"arguments": string(rawJSONOrEmpty(tc.Arguments)),
						},
					})
				}
				item["tool_calls"] = tcs
			}
			msgs = append(msgs, item)
		case RoleTool:
			for i, tr := range m.ToolResults {
				id := tr.ToolCallID
				if id == "" {
					id = fmt.Sprintf("call_%d", i+1)
				}
				msgs = append(msgs, map[string]any{
					"role":         "tool",
					"tool_call_id": id,
					"content":      tr.Content,
				})
			}
		}
	}

	payload := map[string]any{
		"model":    req.Model,
		"messages": msgs,
		"stream":   req.Stream,
	}
	if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  params,
				},
			})
		}
		payload["tools"] = tools
	}
	return json.Marshal(payload)
}

// ParseOpenAIResponse parses an OpenAI/xAI non-streaming Chat Completions response.
func ParseOpenAIResponse(body []byte, status int) (Response, error) {
	if status < 200 || status >= 300 {
		return Response{}, fmt.Errorf("grok: HTTP %d: %s", status, openAIErrMessage(body))
	}
	var resp struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return Response{}, fmt.Errorf("grok: HTTP %d: %s", status, Clip(body, 500))
	}
	out := Response{
		Usage: Usage{
			InputTokens:  resp.Usage.PromptTokens,
			OutputTokens: resp.Usage.CompletionTokens,
		},
	}
	if len(resp.Choices) > 0 {
		ch := resp.Choices[0]
		out.Text = ch.Message.Content
		out.StopReason = ch.FinishReason
		for i, tc := range ch.Message.ToolCalls {
			id := tc.ID
			if id == "" {
				id = fmt.Sprintf("call_%d", i+1)
			}
			out.ToolCalls = append(out.ToolCalls, ToolCall{
				ID:        id,
				Name:      tc.Function.Name,
				Arguments: rawJSONOrEmpty(json.RawMessage(tc.Function.Arguments)),
			})
		}
	}
	return out, nil
}

// ParseOpenAISSE parses an OpenAI/xAI Chat Completions SSE stream.
func ParseOpenAISSE(r io.Reader, onEvent func(Event)) (Response, error) {
	emit := func(ev Event) {
		if onEvent != nil {
			onEvent(ev)
		}
	}
	type tcState struct {
		id   string
		name string
		args strings.Builder
	}
	tcs := map[int]*tcState{}
	var out Response
	var text strings.Builder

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
		var pkt struct {
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage struct {
				PromptTokens     int64 `json:"prompt_tokens"`
				CompletionTokens int64 `json:"completion_tokens"`
			} `json:"usage"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(raw), &pkt); err != nil {
			return fmt.Errorf("grok: bad stream frame: %w", err)
		}
		if len(pkt.Error) > 0 && string(pkt.Error) != "null" {
			err := fmt.Errorf("grok: stream error: %s", openAIErrMessage([]byte(raw)))
			emit(Event{Kind: EventError, Err: err})
			return err
		}
		if pkt.Usage.PromptTokens > 0 {
			out.Usage.InputTokens = pkt.Usage.PromptTokens
		}
		if pkt.Usage.CompletionTokens > 0 {
			out.Usage.OutputTokens = pkt.Usage.CompletionTokens
		}
		if len(pkt.Choices) > 0 {
			ch := pkt.Choices[0]
			if ch.FinishReason != "" {
				out.StopReason = ch.FinishReason
			}
			if ch.Delta.Content != "" {
				text.WriteString(ch.Delta.Content)
				emit(Event{Kind: EventText, Text: ch.Delta.Content})
			}
			for _, d := range ch.Delta.ToolCalls {
				st := tcs[d.Index]
				if st == nil {
					st = &tcState{}
					tcs[d.Index] = st
				}
				if d.ID != "" {
					st.id = d.ID
				}
				if d.Function.Name != "" {
					st.name += d.Function.Name
				}
				if d.Function.Arguments != "" {
					st.args.WriteString(d.Function.Arguments)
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
		return out, fmt.Errorf("grok: stream read: %w", err)
	}
	if err := handleFrame(); err != nil {
		return out, err
	}

	indices := make([]int, 0, len(tcs))
	for idx := range tcs {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	for _, idx := range indices {
		st := tcs[idx]
		id := st.id
		if id == "" {
			id = fmt.Sprintf("call_%d", idx+1)
		}
		tc := ToolCall{
			ID:        id,
			Name:      st.name,
			Arguments: rawJSONOrEmpty(json.RawMessage(st.args.String())),
		}
		out.ToolCalls = append(out.ToolCalls, tc)
		emit(Event{Kind: EventToolCall, ToolCall: tc})
	}
	out.Text = text.String()
	emit(Event{Kind: EventDone, StopReason: out.StopReason, Usage: out.Usage})
	return out, nil
}

func openAIErrMessage(body []byte) string {
	var env struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(body, &env) == nil && env.Error != nil {
		switch e := env.Error.(type) {
		case string:
			if e != "" {
				return e
			}
		case map[string]any:
			if msg, _ := e["message"].(string); msg != "" {
				return msg
			}
		}
	}
	return Clip(body, 500)
}
