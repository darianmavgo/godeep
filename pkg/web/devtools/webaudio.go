package devtools

import (
	"sync"

	"godeep/pkg/web/content"
	recording "github.com/darianmavgo/gomium/web/trace"
)

// WebAudio is what the WebAudio panel hears of the page's audio contexts and nodes
// (blink/renderer/modules/webaudio/inspector_web_audio_agent.cc).

func init() { Register("WebAudio", newWebAudio) }

type webAudio struct {
	s    *Session
	stop func()

	mu   sync.Mutex
	page any             // whose contexts the client knows
	mine map[string]bool // those
	wait []audioEvent    // of a page that isn't shown yet
}

type audioEvent struct {
	context, name string
	params        map[string]any
}

// audioWaits is the most that a page may tell before it is shown.
const audioWaits = 10000

func newWebAudio(s *Session) Part {
	a := &webAudio{s: s}
	return Part{
		Commands: Commands{"enable": a.enable, "disable": a.disable, "getRealtimeData": a.now},
		Page: func(*content.Page) {
			if a.stop != nil {
				a.show()
			}
		},
		Close: func() { _, _ = a.disable(nil) },
	}
}

func (a *webAudio) audio() *recording.Audio { return &a.s.target.Watch().Trace.Audio }

func (a *webAudio) enable(*Call) (any, error) {
	if a.stop == nil {
		a.show()
		a.stop = a.audio().Watch(a.told)
	}
	return nil, nil
}

func (a *webAudio) disable(*Call) (any, error) {
	if a.stop != nil {
		a.stop()
		a.stop = nil
	}
	return nil, nil
}

// show tells of the contexts that the page has, and of what it told as it was loaded.
// Older nodes stay unknown, in Chromium too.
func (a *webAudio) show() {
	l := a.audio().Contexts()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.page, a.mine = any(a.s.page), map[string]bool{}
	mine, wait := map[string]bool{}, a.wait
	a.wait = nil
	for _, e := range wait {
		mine[e.context] = mine[e.context] || e.name == "contextCreated"
	}
	for _, c := range l {
		if c.AudioPage() != a.page {
			delete(mine, c.AudioID())
		} else if id := c.AudioID(); !mine[id] {
			a.mine[id] = true
			a.s.Event("WebAudio.contextCreated", map[string]any{"context": c.AudioState()})
		}
	}
	for _, e := range wait {
		if mine[e.context] || a.mine[e.context] {
			a.send(e)
		}
	}
}

func (a *webAudio) told(page any, context, event string, params map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := audioEvent{context, event, params}
	switch {
	case a.mine[context] || event == "contextCreated" && page == a.page:
		a.send(e)
	case page != nil && page != a.page && len(a.wait) < audioWaits:
		a.wait = append(a.wait, e)
	}
}

func (a *webAudio) send(e audioEvent) {
	a.mine[e.context] = e.name != "contextWillBeDestroyed"
	a.s.Event("WebAudio."+e.name, e.params)
}

func (a *webAudio) now(c *Call) (any, error) {
	var in struct {
		ID string `json:"contextId"`
	}
	if err := need(c, "contextId"); err != nil {
		return nil, err
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if a.stop == nil {
		return nil, &Error{Code: serverError, Message: "Enable agent first."}
	}
	for _, x := range a.audio().Contexts() {
		if x.AudioID() != in.ID || x.AudioPage() != any(a.s.page) {
			continue
		}
		if now := x.AudioNow(); now != nil {
			return map[string]any{"realtimeData": now}, nil
		}
		return nil, &Error{Code: serverError, Message: "ContextRealtimeData is only avaliable for an AudioContext."}
	}
	return nil, &Error{Code: serverError, Message: "Cannot find BaseAudioContext with such id."}
}
