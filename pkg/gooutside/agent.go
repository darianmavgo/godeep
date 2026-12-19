package gooutside

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// AgentRequest is sent over StreamAgent from a godeep peer (e.g. native Mac)
// to a hosted peer running an authenticated host agent CLI (such as `agy`).
type AgentRequest struct {
	Agent        string `json:"agent"`                  // "agy" (default), "claude", "grok"
	Prompt       string `json:"prompt"`                 // user prompt text
	Model        string `json:"model,omitempty"`        // optional model override
	Conversation string `json:"conversation,omitempty"` // optional conversation/session ID to resume
	Continue     bool   `json:"continue,omitempty"`     // continue the most recent host conversation
	Mode         string `json:"mode,omitempty"`         // optional execution mode ("auto", "accept-edits", "plan")
}

// AgentEvent is one newline-delimited JSON event streamed back over StreamAgent.
type AgentEvent struct {
	Kind         string `json:"kind"` // "text", "error", "done"
	Text         string `json:"text,omitempty"`
	Conversation string `json:"conversation,omitempty"`
	Error        string `json:"error,omitempty"`
}

// Agent sends req to the remote peer over StreamAgent and calls onEvent for
// each streamed AgentEvent until "done" or error.
func (c *Client) Agent(ctx context.Context, req AgentRequest, onEvent func(AgentEvent)) error {
	if req.Agent == "" {
		req.Agent = "agy"
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if len(payload) > MaxJSONFrame {
		return fmt.Errorf("gooutside: agent request %d bytes over limit", len(payload))
	}
	st, err := c.sess.OpenStream(ctx)
	if err != nil {
		return err
	}
	defer st.Close()
	if _, err := st.Write([]byte{StreamAgent}); err != nil {
		return err
	}
	if err := binary.Write(st, binary.BigEndian, uint32(len(payload))); err != nil {
		return err
	}
	if _, err := st.Write(payload); err != nil {
		return err
	}
	_ = st.Close() // half-close write side so the server knows the request is complete

	sc := bufio.NewScanner(st)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	sawDone := false
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev AgentEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			return fmt.Errorf("gooutside: bad agent event: %w", err)
		}
		if onEvent != nil {
			onEvent(ev)
		}
		switch ev.Kind {
		case "error":
			if ev.Error == "" {
				return errors.New("gooutside: remote agent error")
			}
			return errors.New(ev.Error)
		case "done":
			sawDone = true
		}
	}
	if err := sc.Err(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if !sawDone {
		return errors.New("gooutside: agent stream closed before completion")
	}
	return nil
}

func serveAgent(ctx context.Context, st Stream, fn func(context.Context, AgentRequest, func(AgentEvent) error) error) {
	writeEvent := func(ev AgentEvent) error {
		b, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		b = append(b, '\n')
		_, err = st.Write(b)
		return err
	}
	var n uint32
	if err := binary.Read(st, binary.BigEndian, &n); err != nil {
		return
	}
	if n > MaxJSONFrame {
		_ = writeEvent(AgentEvent{Kind: "error", Error: fmt.Sprintf("agent request %d bytes over limit", n)})
		return
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(st, buf); err != nil {
		return
	}
	var req AgentRequest
	if err := json.Unmarshal(buf, &req); err != nil {
		_ = writeEvent(AgentEvent{Kind: "error", Error: fmt.Sprintf("invalid agent request: %v", err)})
		return
	}
	if fn == nil {
		_ = writeEvent(AgentEvent{Kind: "error", Error: "this peer does not expose a host agent bridge"})
		return
	}
	if err := fn(ctx, req, writeEvent); err != nil {
		_ = writeEvent(AgentEvent{Kind: "error", Error: err.Error()})
		return
	}
	_ = writeEvent(AgentEvent{Kind: "done"})
}
