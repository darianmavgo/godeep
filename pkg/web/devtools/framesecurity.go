package devtools

import (
	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
	"net/url"
)

// How a frame is shut off from others, as the Application panel shows it under Frames:
// Network.getSecurityIsolationStatus (network_handler.cc) and the permissions policy of
// Page (inspector_page_agent.cc). Gomium knows no origin trials.

func init() {
	Join("Network", func(s *Session) Part {
		return Part{Commands: Commands{"getSecurityIsolationStatus": func(c *Call) (any, error) {
			var in struct {
				FrameID string `json:"frameId"`
			}
			if err := c.Bind(&in); err != nil {
				return nil, err
			}
			status := map[string]any{}
			if s.worker() != nil { // whatever frame is asked for; it has no opener, and its policies aren't told
				if c.Page != nil {
					status["coep"] = isolationStatus(c.Page.Security())["coep"]
				}
			} else if p := s.pageOf(in.FrameID); p != nil {
				status = isolationStatus(p.Security())
			}
			return map[string]any{"status": status}, nil
		}}}
	})
	Join("Page", func(s *Session) Part {
		of := func(missing error, answer func(*content.Page) any) Command {
			return func(c *Call) (any, error) {
				var in struct {
					FrameID string `json:"frameId"`
				}
				if err := c.Bind(&in); err != nil {
					return nil, err
				}
				p := s.pageOf(in.FrameID)
				if p == nil {
					return nil, missing
				}
				return answer(p), nil
			}
		}
		return Part{Commands: Commands{
			"getPermissionsPolicyState": of(&Error{Code: serverError, Message: "No frame for given id found in this target"}, func(p *content.Page) any {
				return map[string]any{"states": featureStates(p.Security(), s.FrameID())}
			}),
			"getOriginTrials": of(invalid("Invalid frame id"), func(*content.Page) any { return map[string]any{"originTrials": []any{}} }),
		}}
	})
}

// policyStatus is that of an opener or embedder policy.
type policyStatus struct {
	Value      string `json:"value"`
	Reported   string `json:"reportOnlyValue"`
	To         string `json:"reportingEndpoint,omitempty"`
	ReportedTo string `json:"reportOnlyReportingEndpoint,omitempty"`
}

var openers = map[string]string{"": "UnsafeNone", "same-origin": "SameOrigin", "same-origin-allow-popups": "SameOriginAllowPopups",
	content.OpenerAndEmbedder: "SameOriginPlusCoep", "noopener-allow-popups": "NoopenerAllowPopups"}

var embedders = map[string]string{"": "None", "credentialless": "Credentialless", "require-corp": "RequireCorp"}

func isolationStatus(f content.FrameSecurity) map[string]any {
	out := map[string]any{
		"coop": policyStatus{openers[f.Opener], openers[f.OpenerReported], f.OpenerTo, f.OpenerReportedTo},
		"coep": policyStatus{embedders[f.Embedder], embedders[f.EmbedderReported], f.EmbedderTo, f.EmbedderReportedTo},
	}
	type policy struct {
		Directives string `json:"effectiveDirectives"`
		Enforced   bool   `json:"isEnforced"`
		Source     string `json:"source"`
	}
	var l []policy
	for _, c := range f.Policies {
		source := "HTTP"
		if c.Meta {
			source = "Meta"
		}
		l = append(l, policy{c.Text(), !c.ReportOnly, source})
	}
	if l != nil {
		out["csp"] = l
	}
	return out
}

type featureState struct {
	Feature string        `json:"feature"`
	Allowed bool          `json:"allowed"`
	Locator *blockLocator `json:"locator,omitempty"`
}

type blockLocator struct {
	FrameID string `json:"frameId"`
	Reason  string `json:"blockReason"`
}

func featureStates(f content.FrameSecurity, frame string) (out []featureState) {
	for _, x := range f.Features {
		s := featureState{Feature: x.Name, Allowed: x.Allowed}
		if !x.Allowed {
			s.Locator = &blockLocator{frame, "Header"}
			if x.InFrame {
				s.Locator.Reason = "IframeAttribute"
			}
		}
		out = append(out, s)
	}
	return out
}

// domainAndRegistry is what one owner registers of the host of u, "" if that is an address
// or has no more than one name.
func domainAndRegistry(u *url.URL) string {
	if host := u.Hostname(); cookies.Registrable(host) {
		return cookies.RegistrableDomain(host)
	}
	return ""
}
