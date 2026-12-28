package devtools

import "godeep/pkg/web/content"

// CrashReportContext is what the scripts of the page and its frames want to have in a
// report of a crash. The Application panel has it below the Reporting API.

func init() {
	Register("CrashReportContext", func(s *Session) Part {
		return Part{Commands: Commands{"getEntries": func(*Call) (any, error) {
			entries := []any{}
			s.frameTree(func(p *content.Page, of map[string]any) {
				if p == nil {
					return
				}
				for _, e := range p.CrashReport() {
					entries = append(entries, map[string]any{"key": e[0], "value": e[1], "frameId": of["frame"].(frame).ID})
				}
			})
			return map[string]any{"entries": entries}, nil
		}}}
	})
}
