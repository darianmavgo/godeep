package devtools

import "cmp"

// The message boxes of a page as clients have them: they hear of each, and can answer in the
// person's place (content/browser/devtools/protocol/devtools_javascript_dialog_manager.cc).

// Asker is a Target whose page can have a message box.
type Asker interface {
	// Reply answers the one that the tab has, from any goroutine. It reports false without one.
	Reply(ok bool, text string) bool
	// Unheard is called when a client that heard of them has gone.
	Unheard()
}

func init() {
	Join("Page", func(s *Session) Part {
		return Part{
			Commands: Commands{
				"enable":  func(*Call) (any, error) { s.hears.Store(true); return nil, nil },
				"disable": func(*Call) (any, error) { s.unhear(); return nil, nil },
			},
			// The script that asks holds the page.
			Direct: Commands{"handleJavaScriptDialog": s.reply},
		}
	})
}

func (s *Session) unhear() {
	if a, ok := s.target.(Asker); s.hears.Swap(false) && ok {
		a.Unheard()
	}
}

func (s *Session) reply(c *Call) (any, error) {
	var in struct {
		Accept bool   `json:"accept"`
		Text   string `json:"promptText"`
	}
	if err := cmp.Or(need(c, "accept"), c.Bind(&in)); err != nil {
		return nil, err
	}
	if a, ok := s.target.(Asker); !ok || !a.Reply(in.Accept, in.Text) {
		return nil, invalid("No dialog is showing")
	}
	return nil, nil
}

// Asked is a message box of a page: alert, confirm, prompt or beforeunload.
type Asked struct {
	Kind, URL, Frame, Message, Text string
	Seen                            bool // the person can answer too
}

// Asks tells of one, from any goroutine, and reports whether a client has heard of it. s speaks
// for all sessions on its connection that are with the tab.
func (s *Session) Asks(a Asked) (heard bool) {
	for _, c := range s.same() {
		if c.hears.Load() {
			heard = true
			c.Event("Page.javascriptDialogOpening", map[string]any{"url": a.URL, "frameId": a.Frame, "message": a.Message, "type": a.Kind, "hasBrowserHandler": a.Seen, "defaultPrompt": a.Text})
		}
	}
	return heard
}

// Hears reports whether a client would hear of a message box.
func (s *Session) Hears() bool {
	for _, c := range s.same() {
		if c.hears.Load() {
			return true
		}
	}
	return false
}

// Replied tells of the answer that a message box got.
func (s *Session) Replied(frame string, ok bool, text string) {
	for _, c := range s.same() {
		if c.hears.Load() {
			c.Event("Page.javascriptDialogClosed", map[string]any{"frameId": frame, "result": ok, "userInput": text})
		}
	}
}
