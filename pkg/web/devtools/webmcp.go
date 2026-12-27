package devtools

import (
	"encoding/json"
	"regexp"
)

// WebMCP: the tools that pages offer to agents (blink's inspector_web_mcp_agent.cc).
// Pages have document.modelContext only in an origin trial of Chromium 162, and
// Gomium takes part in none: so there is never a tool, and this answers as Chromium
// does for a page without any.

func init() { Register("WebMCP", newWebMCP) }

// token is the form of IDs in Chromium (base::UnguessableToken).
var token = regexp.MustCompile(`^[0-9A-F]{32}$`)

func newWebMCP(s *Session) Part {
	on := false
	return Part{Commands: Commands{
		"enable":  func(*Call) (any, error) { on = true; return nil, nil },
		"disable": func(*Call) (any, error) { on = false; return nil, nil },
		"invokeTool": func(c *Call) (any, error) {
			var in struct {
				FrameID string          `json:"frameId"`
				ID      *string         `json:"toolId"`
				Name    *string         `json:"toolName"`
				Input   json.RawMessage `json:"input"`
			}
			if err := c.Bind(&in); err != nil {
				return nil, err
			}
			if err := need(c, "frameId"); err != nil {
				return nil, err
			}
			switch {
			case !on:
				return nil, &Error{Code: serverError, Message: "WebMCP domain is not enabled"}
			case in.FrameID != s.FrameID() && frameAt(c.Page, in.FrameID) == nil:
				return nil, &Error{Code: invalidParams, Message: "No frame for given id found"}
			case (in.ID == nil) == (in.Name == nil):
				return nil, &Error{Code: invalidParams, Message: "Exactly one of toolId and toolName must be specified"}
			case in.ID != nil && !token.MatchString(*in.ID):
				return nil, &Error{Code: invalidParams, Message: "Invalid toolId"}
			}
			return nil, &Error{Code: invalidParams, Message: "Tool not found"}
		},
		"cancelInvocation": func(c *Call) (any, error) {
			var in struct {
				ID string `json:"invocationId"`
			}
			if err := c.Bind(&in); err != nil {
				return nil, err
			}
			if err := need(c, "invocationId"); err != nil {
				return nil, err
			}
			if !token.MatchString(in.ID) {
				return nil, &Error{Code: invalidParams, Message: "Invalid invocation id"}
			}
			return nil, &Error{Code: invalidParams, Message: "No pending execution for invocation id"}
		},
	}}
}
