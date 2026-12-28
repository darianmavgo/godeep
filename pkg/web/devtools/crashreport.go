package devtools

import (
	"encoding/json"

	"godeep/pkg/web/content"
)

// CrashReportContext is what pages would have a report of their crash say, with
// window.crashReport (core/inspector/inspector_crash_report_context_agent.cc).

func init() { Register("CrashReportContext", newCrashReport) }

type crashEntry struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Frame string `json:"frameId"`
}

func newCrashReport(s *Session) Part {
	return Part{Commands: Commands{
		"getEntries": func(*Call) (any, error) {
			l := []crashEntry{}
			s.frameTree(func(p *content.Page, of map[string]any) {
				if p == nil || p.Runtime == nil {
					return
				}
				v, err := p.Runtime.Call("__crashEntries")
				text, _ := v.(string)
				var kept [][2]string
				if err != nil || json.Unmarshal([]byte(text), &kept) != nil {
					return
				}
				for _, e := range kept {
					l = append(l, crashEntry{e[0], e[1], of["frame"].(frame).ID})
				}
			})
			return map[string]any{"entries": l}, nil
		},
	}}
}
