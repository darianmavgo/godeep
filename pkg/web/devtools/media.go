package devtools

import (
	"sync/atomic"

	"godeep/pkg/web/content"
)

// Media is what the Media panel hears of the players of the page
// (blink/renderer/core/inspector/inspector_media_agent.cc).

func init() { Register("Media", newMedia) }

type media struct {
	s    *Session
	on   bool
	stop func()
	seen map[*content.MediaPlayer]*content.MediaSeen
	due  atomic.Bool // news is on its way
}

func newMedia(s *Session) Part {
	m := &media{s: s}
	return Part{
		Commands: Commands{
			"enable": func(*Call) (any, error) {
				if !m.on {
					m.on = true
					m.listen(s.page)
				}
				return nil, nil
			},
			"disable": func(*Call) (any, error) { m.quiet(); m.on = false; return nil, nil },
		},
		Page: func(p *content.Page) {
			if m.on {
				m.quiet()
				m.listen(p)
			}
		},
		Close: m.quiet,
	}
}

func (m *media) quiet() {
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
}

// listen begins with what the players there did before.
func (m *media) listen(p *content.Page) {
	if p == nil {
		return
	}
	m.seen = map[*content.MediaPlayer]*content.MediaSeen{}
	log := p.MediaLog()
	m.stop = log.Watch(func() {
		if !m.due.Swap(true) { // what comes together goes together
			m.s.target.Do(func(*content.Page) { m.s.guard("Media", func() { m.tell(log) }) })
		}
	})
	m.tell(log)
}

func (m *media) tell(log *content.MediaLog) {
	m.due.Store(false)
	if m.stop == nil || m.s.page == nil || m.s.page.MediaLog() != log {
		return
	}
	for _, p := range log.Players() {
		seen, first := m.seen[p], false
		if seen == nil {
			seen, first = &content.MediaSeen{}, true
			m.seen[p] = seen
			player := map[string]any{"playerId": p.ID}
			if p.Node != nil {
				player["domNodeId"] = m.s.Nodes().Backend(p.Node)
			}
			m.s.Event("Media.playerCreated", map[string]any{"player": player})
		}
		n := p.News(seen)
		send := func(event, name string, l any, some int) {
			if some > 0 || first {
				m.s.Event("Media."+event, map[string]any{"playerId": p.ID, name: l})
			}
		}
		send("playerPropertiesChanged", "properties", listed(n.Properties), len(n.Properties))
		send("playerMessagesLogged", "messages", listed(n.Messages), len(n.Messages))
		send("playerEventsAdded", "events", listed(n.Events), len(n.Events))
		send("playerErrorsRaised", "errors", listed(n.Errors), len(n.Errors))
	}
}

// listed is l as a list, also if it is empty.
func listed[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}
