package content

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/debuglog"
	"github.com/darianmavgo/gomium/web/js"
)

// What a page does, for the log that its fetcher has (fetch.Fetcher.SetDebug).

func (p *Page) debugAddress() string {
	if p.srcdoc {
		return "about:srcdoc"
	}
	if p.blank {
		return aboutBlank
	}
	return debuglog.AddressOf(p.URL)
}

func (p *Page) logLoad(step string) {
	p.traceLoad(step)
	if l := p.fetcher.Debug(); l.On() && !p.blank { // Chromium tells nobody of it
		l.Add(debuglog.Load, step+"; "+p.debugAddress())
	}
}

// logScript is told before the script called name runs; one without an
// address is in the document.
func (p *Page) logScript(name string) {
	if l := p.fetcher.Debug(); l.On() {
		if strings.Contains(name, "://") && name != p.URL {
			name = debuglog.AddressOf(name)
		} else {
			name = "in " + p.debugAddress()
		}
		l.Add(debuglog.Script, name)
	}
}

func (p *Page) logConsole(level, text string) {
	if l := p.fetcher.Debug(); l.On() {
		l.Add(debuglog.Console, debuglog.Text(p.URL, text), append([]string{"level", level}, l.Secret("text", text)...)...)
	}
}

// logStorage is told of a change.
func (p *Page) logStorage(which, what, key, value string) {
	if l := p.fetcher.Debug(); l.On() {
		host := ""
		if u, err := url.Parse(p.URL); err == nil {
			host = u.Host
		}
		l.Add(debuglog.Storage, which+" "+what+" "+debuglog.Text(p.URL, key), append(append([]string{"of", host}, l.Secret("key", key)...), l.Secret("value", value)...)...)
	}
}

// logWork is told of n elements that got their styles, or of a layout.
func (p *Page) logWork(what string, n int) {
	if l := p.fetcher.Debug(); n > 0 && l.On() {
		l.Add(what, p.debugAddress(), "elements", strconv.Itoa(n))
	}
}

// logThrown is told of an error that nothing has caught.
func (p *Page) logThrown(t js.Thrown) {
	l := p.fetcher.Debug()
	if !l.On() {
		return
	}
	at := ""
	if t.Script != "" {
		at = "in the document"
		if strings.Contains(t.Script, "://") && t.Script != p.URL {
			at = debuglog.AddressOf(t.Script)
		}
		at += " " + strconv.Itoa(t.Line) + ":" + strconv.Itoa(t.Column)
	}
	text := func(s string) string { return debuglog.Text(p.URL, s) }
	var stack []string
	for i, line := range strings.Split(t.Stack, "\n") {
		if i > 0 && len(stack) < 12 {
			stack = append(stack, text(line))
		}
	}
	keys := make([]string, len(t.Keys))
	for i, k := range t.Keys {
		keys[i] = text(k)
	}
	facts := []string{"kind", t.Kind, "at", at, "type", t.Type, "name", text(t.Name), "message", text(t.Message), "stack", strings.Join(stack, " | "), "keys", strings.Join(keys, " | ")}
	facts = append(facts, l.Secret("message", t.Message)...)
	facts = append(facts, l.Secret("stack", t.Stack)...)
	facts = append(facts, l.Secret("keys", strings.Join(t.Keys, "\n"))...)
	l.Add(debuglog.Thrown, p.debugAddress(), facts...)
}

// logMessage is told of a message from p to another window, or to p from there.
// result says what became of it.
func (p *Page) logMessage(step, data, from, to, result string) {
	if l := p.fetcher.Debug(); l.On() {
		l.Add(debuglog.Message, step+"; "+p.debugAddress(), "bytes", strconv.Itoa(len(data)), "from", from, "to", to, "result", result)
	}
}

func (p *Page) logWorker(step, address, why string) {
	if l := p.fetcher.Debug(); l.On() {
		l.Add(debuglog.Worker, step+"; "+debuglog.AddressOf(address), "of", p.debugAddress(), "error", debuglog.Text(p.URL, why))
	}
}
