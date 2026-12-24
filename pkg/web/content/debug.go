package content

import (
	"net/url"
	"strconv"
	"strings"

	"godeep/pkg/web/debuglog"
)

// What a page does, for the log that its fetcher has (fetch.Fetcher.SetDebug).

func (p *Page) debugAddress() string {
	if p.srcdoc {
		return "about:srcdoc"
	}
	return debuglog.AddressOf(p.URL)
}

func (p *Page) logLoad(step string) {
	if l := p.fetcher.Debug(); l.On() {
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
