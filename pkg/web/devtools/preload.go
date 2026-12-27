package devtools

import "godeep/pkg/web/content"

// Preload tells of speculation rules and of the pages that they had asked for before
// somebody went there (inspector_preload_agent.cc, preload_handler.cc).

func init() { Register("Preload", newPreload) }

type preload struct {
	s    *Session
	on   bool
	stop func()
}

type ruleSet struct {
	ID       string `json:"id"`
	LoaderID string `json:"loaderId"`
	Source   string `json:"sourceText"`
	Node     int    `json:"backendNodeId,omitempty"`
	URL      string `json:"url,omitempty"`
	Request  string `json:"requestId,omitempty"`
	Wrong    string `json:"errorType,omitempty"`
	Why      string `json:"errorMessage,omitempty"`
	Tag      string `json:"tag,omitempty"`
}

type preloadKey struct {
	LoaderID string `json:"loaderId"`
	Action   string `json:"action"`
	URL      string `json:"url"`
	Form     bool   `json:"formSubmission,omitempty"`
	Hint     string `json:"targetHint,omitempty"`
}

type preloadSource struct {
	Key   preloadKey `json:"key"`
	Sets  []string   `json:"ruleSetIds"`
	Nodes []int      `json:"nodeIds"`
}

func newPreload(s *Session) Part {
	p := &preload{s: s}
	return Part{
		Commands: Commands{
			"enable": func(*Call) (any, error) {
				p.end()
				p.on = true
				s.Event("Preload.preloadEnabledStateUpdated", map[string]any{"disabledByPreference": s.page != nil && s.page.PreloadsOff(), "disabledByDataSaver": false, "disabledByBatterySaver": false,
					"disabledByHoldbackPrefetchSpeculationRules": false, "disabledByHoldbackPrerenderSpeculationRules": false})
				p.watch(s.page)
				return nil, nil
			},
			"disable": func(*Call) (any, error) {
				p.on = false
				p.end()
				return nil, nil
			},
		},
		Page: func(page *content.Page) {
			p.end()
			if p.on {
				p.watch(page)
			}
		},
		Close: p.end,
	}
}

func (p *preload) end() {
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
}

func (p *preload) watch(page *content.Page) {
	if page == nil {
		return
	}
	s, frame, loader := p.s, p.s.FrameID(), p.s.LoaderID()
	key := func(k content.PreloadKey) preloadKey { return preloadKey{loader, k.Action, k.URL, k.Form, k.Hint} }
	p.stop = page.WatchPreloads(&content.PreloadWatcher{
		Added: func(r *content.RuleSet) {
			out := ruleSet{ID: r.ID(), LoaderID: loader, Source: r.Source, URL: r.URL, Request: r.Request, Wrong: r.Wrong, Why: r.Why, Tag: r.Tag}
			if r.Node != nil {
				out.Node = s.Nodes().Backend(r.Node)
			}
			s.Event("Preload.ruleSetUpdated", map[string]any{"ruleSet": out})
		},
		Removed: func(id string) { s.Event("Preload.ruleSetRemoved", map[string]any{"id": id}) },
		Tried: func(t content.Preload) {
			if t.Action != "Prefetch" {
				s.Event("Preload.prerenderStatusUpdated", map[string]any{"key": key(t.PreloadKey), "pipelineId": t.Pipeline, "status": t.Status, "prerenderStatus": t.Detail})
				return
			}
			s.Event("Preload.prefetchStatusUpdated", map[string]any{"key": key(t.PreloadKey), "pipelineId": t.Pipeline, "initiatingFrameId": frame, "prefetchUrl": t.URL,
				"status": t.Status, "prefetchStatus": t.Detail, "requestId": t.Request})
		},
		Sources: func(l []content.PreloadSource) {
			out := []preloadSource{}
			for _, f := range l {
				o := preloadSource{key(f.PreloadKey), f.Sets, []int{}}
				for _, n := range f.Links {
					o.Nodes = append(o.Nodes, s.Nodes().Backend(n))
				}
				out = append(out, o)
			}
			s.Event("Preload.preloadingAttemptSourcesUpdated", map[string]any{"loaderId": loader, "preloadingAttemptSources": out})
		},
	})
}
