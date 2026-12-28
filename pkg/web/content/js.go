package content

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"image"
	"image/color"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"weak"

	"godeep/board/speakers"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/debuglog"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/raster"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/webrtc"
)

// ConsoleEntry records one console.* call, REPL input/result, or uncaught error.
type ConsoleEntry struct {
	ID    int    `json:"id"`
	Time  int64  `json:"time_ms"`
	Level string `json:"level"` // "log", "info", "warn", "error", "debug", "eval", "result"
	Text  string `json:"text"`
	// Source is the part of the browser that says it, "" for a script (see AddNote).
	Source string `json:"source,omitempty"`
	URL    string `json:"url,omitempty"`  // what it is about, for a note
	Line   int    `json:"line,omitempty"` // in that, counting from 1; 0 if none is known
	// Request names the request that it is about: NetworkEntry.Request.
	Request string `json:"request,omitempty"`
	// Category is a ConsoleMessageCategory of Chromium, "" for none.
	Category string `json:"category,omitempty"`
	// Frames are the functions that ran, the innermost first, if a script waited for it.
	Frames []fetch.StackFrame `json:"-"`
	// Here is what ran when a script had the browser say it, and Led what led to that.
	Here []v8.Frame `json:"-"`
	Led  *v8.Chain  `json:"-"`
}

// NetworkEntry records one HTTP/resource/fetch request performed for the page.
type NetworkEntry struct {
	ID         int    `json:"id"`
	Time       int64  `json:"time_ms"`
	Kind       string `json:"kind"` // "document", "fetch", "script", "stylesheet", "image", "iframe"
	Method     string `json:"method"`
	URL        string `json:"url"`
	Status     int    `json:"status"`
	Protocol   string `json:"protocol,omitempty"`
	FromCache  bool   `json:"from_cache,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	Bytes      int    `json:"bytes"`
	WireBytes  int    `json:"wire_bytes,omitempty"`
	Error      string `json:"error,omitempty"`
	ReqBody    string `json:"req_body,omitempty"`
	ResBody    string `json:"res_body,omitempty"`
	// Origin is the Origin header the request carried (CORS subresources,
	// cross-origin fetches, non-GET/HEAD requests, and form POSTs).
	Origin string `json:"origin,omitempty"`
	// Referer is the Referer header the request carried: for subresources,
	// strict-origin-when-cross-origin from the page URL (fetch.ReferrerHeader,
	// which readRef and fetch() send); "" for documents and WebSockets.
	Referer string `json:"referer,omitempty"`
	// Request is the request's name in the developer tools' Network domain, "" if it has none.
	Request string `json:"request,omitempty"`
}

const (
	maxConsoleEntries = 500
	maxNetworkEntries = 300
)

func previewText(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "…(truncated)"
}

// AddConsole appends what the browser says to the console and bumps DevToolsRev.
func (p *Page) AddConsole(level, text string) { p.note(FromOther, level, text, text) }

// addConsole adds what a script says. It has another text for the log; without a text
// for the developer tools there is only that.
func (p *Page) addConsole(level, text, log string) { p.note("", level, text, log) }

func (p *Page) note(source, level, text, log string) {
	if p == nil {
		return
	}
	if p.self != nil && p.self.sw != nil && level == "error" && text != "" {
		p.self.swHub.informOfError(p.self.sw, text, p.self.url, 0, -1)
	}
	if p.boss != nil || p.hosts != nil {
		p.tells().note(source, level, text, log)
		return
	}
	p.logConsole(level, log)
	if text == "" && log != "" {
		return
	}
	if source != "" && level != "eval" && level != "result" {
		p.showNote(source, level, text, "", 0)
	}
	p.showConsole(level, text, source)
}

// showConsole adds a line to the console of the developer tools, and to that of
// the page around a frame, which has the lines of all its frames.
func (p *Page) showConsole(level, text, source string) {
	if p.onConsole != nil {
		p.onConsole(level, text, source)
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	p.nextConsoleID++
	p.Console = append(p.Console, ConsoleEntry{
		ID:     p.nextConsoleID,
		Time:   time.Now().UnixMilli(),
		Level:  level,
		Text:   text,
		Source: source,
	})
	if len(p.Console) > maxConsoleEntries { // append moves the rest when the room is used up
		p.Console = p.Console[len(p.Console)-maxConsoleEntries:]
	}
	p.DevToolsRev++
}

func (p *Page) noteStatus(status int, address, request string) {
	p.tells().showEntry(p.placed(address, ConsoleEntry{Source: FromNetwork, Level: "error", URL: address, Request: request,
		Text: fmt.Sprintf("Failed to load resource: the server responded with a status of %d (%s)", status, http.StatusText(status))}))
}

// AddNetwork appends a network request entry and bumps DevToolsRev.
func (p *Page) AddNetwork(e NetworkEntry) {
	if p == nil {
		return
	}
	if e.Status/100 == 2 && (e.Kind == "fetch" || e.Kind == "xhr") {
		p.answered.Add(1)
	}
	if p.boss != nil || p.hosts != nil {
		p.tells().AddNetwork(e)
		return
	}
	if e.Status >= 400 {
		p.noteStatus(e.Status, e.URL, e.Request)
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	if e.Referer == "" && e.Kind != "document" && e.Kind != "websocket" {
		if d := p.docSeen(); d.base != nil {
			if u, err := url.Parse(e.URL); err == nil {
				e.Referer = d.referrerFor(fetch.Resolve(d.base, u))
			}
		}
	}
	p.nextNetworkID++
	e.ID = p.nextNetworkID
	if e.Time == 0 {
		e.Time = time.Now().UnixMilli()
	}
	p.Network = append(p.Network, e)
	if len(p.Network) > maxNetworkEntries {
		p.Network = p.Network[len(p.Network)-maxNetworkEntries:]
	}
	p.DevToolsRev++
}

// PrependNetwork inserts a network entry (such as the initial document fetch) at the front.
func (p *Page) PrependNetwork(e NetworkEntry) {
	if p == nil {
		return
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	p.nextNetworkID++
	e.ID = p.nextNetworkID
	if e.Time == 0 {
		e.Time = time.Now().UnixMilli()
	}
	p.Network = append([]NetworkEntry{e}, p.Network...)
	if len(p.Network) > maxNetworkEntries {
		p.Network = p.Network[:maxNetworkEntries]
	}
	p.DevToolsRev++
}

func (p *Page) prependNetworkSlice(entries []NetworkEntry) {
	if p == nil || len(entries) == 0 {
		return
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	combined := make([]NetworkEntry, 0, len(entries)+len(p.Network))
	combined = append(combined, entries...)
	combined = append(combined, p.Network...)
	if len(combined) > maxNetworkEntries {
		combined = combined[len(combined)-maxNetworkEntries:]
	}
	p.Network = combined
	p.DevToolsRev++
}

// ClearConsole removes recorded console entries and bumps DevToolsRev.
func (p *Page) ClearConsole() {
	if p == nil {
		return
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	p.Console = nil
	p.DevToolsRev++
}

// ClearNetwork removes recorded network entries and bumps DevToolsRev.
func (p *Page) ClearNetwork() {
	if p == nil {
		return
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	p.Network = nil
	p.DevToolsRev++
}

// ConsoleSnapshot returns a copy of all recorded console entries.
func (p *Page) ConsoleSnapshot() []ConsoleEntry {
	if p == nil {
		return nil
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	out := make([]ConsoleEntry, len(p.Console))
	copy(out, p.Console)
	return out
}

// NetworkSnapshot returns a copy of all recorded network entries.
func (p *Page) NetworkSnapshot() []NetworkEntry {
	if p == nil {
		return nil
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	out := make([]NetworkEntry, len(p.Network))
	copy(out, p.Network)
	return out
}

// TelemetrySummary returns the current DevTools revision plus error counts for toolbar badges.
func (p *Page) TelemetrySummary() (rev uint64, consoleErrs int, netErrs int) {
	if p == nil {
		return 0, 0, 0
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	for _, c := range p.Console {
		if c.Level == "error" {
			consoleErrs++
		}
	}
	for _, n := range p.Network {
		if n.Error != "" || n.Status >= 400 {
			netErrs++
		}
	}
	return p.DevToolsRev, consoleErrs, netErrs
}

// Origin returns the page's scheme://host origin, if any.
func (p *Page) Origin() string {
	if p == nil {
		return ""
	}
	return p.origin
}

// CookiesSnapshot returns visible document cookies as key -> value pairs.
func (p *Page) CookiesSnapshot() map[string]string {
	out := map[string]string{}
	if p == nil {
		return out
	}
	if p.fetcher != nil && p.fetcher.Cookies != nil && p.Base != nil {
		raw := p.fetcher.Cookies.DocumentCookie(p.cookieURL(), p.cookiesOf(p.cookieURL()))
		for _, part := range strings.Split(raw, ";") {
			part = strings.TrimSpace(part)
			if k, v, ok := strings.Cut(part, "="); ok {
				out[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		return out
	}
	for k, v := range p.cookies {
		out[k] = v
	}
	return out
}

// LocalStorageSnapshot returns origin-scoped localStorage entries.
func (p *Page) LocalStorageSnapshot() map[string]string {
	out := map[string]string{}
	if p == nil {
		return out
	}
	if p.store != nil && p.storageKey() != "" {
		if m, err := p.store.WebStorageList(p.ctxOrBG(), p.storageKey()); err == nil {
			return m
		}
	}
	for k, v := range p.localStorage {
		out[k] = v
	}
	return out
}

// SessionStorageSnapshot returns a copy of this page's origin-scoped sessionStorage entries.
func (p *Page) SessionStorageSnapshot() map[string]string {
	out := map[string]string{}
	if p == nil {
		return out
	}
	sessionMu.Lock()
	defer sessionMu.Unlock()
	for k, v := range p.sessionBucket() {
		out[k] = v
	}
	return out
}

func (p *Page) sessionOriginKey() string {
	if p != nil && p.storageKey() != "" {
		return p.storageKey()
	}
	return "null"
}

// sessionBucket needs sessionMu.
func (p *Page) sessionBucket() map[string]string {
	if p == nil {
		return map[string]string{}
	}
	if p.sessionStorage == nil {
		p.sessionStorage = map[string]map[string]string{}
	}
	key := p.sessionOriginKey()
	bucket := p.sessionStorage[key]
	if bucket == nil {
		bucket = map[string]string{}
		p.sessionStorage[key] = bucket
	}
	return bucket
}

// DeliverMessage dispatches a MessageEvent on window with JSON-decoded data
// and origin (used for cross-window popup/opener postMessage delivery).
func (p *Page) DeliverMessage(dataJSON, origin string) { p.deliverMessage(dataJSON, origin, nil) }

// deliverMessage is DeliverMessage of one that led knows the sender of.
func (p *Page) deliverMessage(dataJSON, origin string, led *v8.Sent) {
	if p == nil || p.Runtime == nil {
		return
	}
	rt := p.Runtime
	rt.PostAll(func() {
		rt.V8().LedBy(led, func() { _, _ = rt.Call("__deliverWindowMessage", dataJSON, origin) })
	})
}

// isExecutableScript reports whether a <script> element holds JavaScript, or an
// import map, which counts from where it is among the scripts. Those meant for
// old browsers only don't count: nomodule, and for with an event other than the
// load of the window.
func isExecutableScript(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement || n.Tag != "script" {
		return false
	}
	t := strings.ToLower(strings.TrimSpace(n.Get("type")))
	if i := strings.IndexByte(t, ';'); i >= 0 {
		t = strings.TrimSpace(t[:i])
	}
	switch t {
	case "", "text/javascript", "application/javascript", "application/x-javascript",
		"text/ecmascript", "application/ecmascript":
		if n.HasAttr("nomodule") {
			return false
		}
		if n.HasAttr("for") && n.HasAttr("event") {
			event := strings.ToLower(strings.TrimSpace(n.Get("event")))
			return strings.EqualFold(strings.TrimSpace(n.Get("for")), "window") && (event == "onload" || event == "onload()")
		}
		return true
	case "module", "importmap", "speculationrules":
		return true
	}
	return false
}

// hasExecutableScripts reports whether a page needs a JavaScript engine: it
// has a script, or an event attribute such as onclick.
func hasExecutableScripts(doc *dom.Node) bool {
	found := false
	doc.Walk(func(n *dom.Node) {
		if found {
			return
		}
		if isExecutableScript(n) && !isImportMap(n) {
			found = true
			return
		}
		if n.Type == dom.TypeElement {
			for k, v := range n.Attr {
				if len(k) > 2 && k[:2] == "on" && strings.TrimSpace(v) != "" {
					found = true
				}
			}
		}
	})
	return found
}

// WakeLocked reports whether the page currently holds an active Screen Wake Lock.
func (p *Page) WakeLocked() bool {
	if p == nil {
		return false
	}
	return p.wakeLocks.Load() > 0
}

// Close releases the page's JavaScript runtime and any open WebSockets.
func (p *Page) Close() error {
	if p == nil {
		return nil
	}
	p.wakeLocks.Store(0)
	p.asks.end()
	if p.unwatchKept != nil {
		p.unwatchKept()
		p.unwatchKept = nil
	}
	p.stopAsyncImages()
	p.endPictureWait()
	p.closeFrames()
	p.closeWorkers()
	p.closeSqueezers()
	if p.ports != nil {
		p.ports.leave(p)
	}
	p.inbox.close()
	if p.unwatchCookies != nil {
		p.unwatchCookies()
		p.unwatchCookies = nil
	}
	if p.idb != nil {
		p.idb.Leave(p)
	}
	if p.win != nil {
		p.win.leave(p)
	}
	if p.broadcast != nil {
		p.broadcast.Unregister(p)
	}
	p.fetchMu.Lock()
	cancels := p.fetchCancels
	p.fetchCancels = nil
	p.fetchMu.Unlock()
	for id, a := range p.answers {
		if a.keep { // goes on, but nobody reads it
			delete(cancels, id)
			a.drop()
		}
	}
	for _, cancel := range cancels {
		cancel()
	}
	p.leaveSW()
	p.closeMedia()
	p.captures.stop()
	if p.rtc != nil {
		p.rtc.Close()
		p.rtc = nil
		p.rtcSend.Store(nil)
	}
	if p.unwatchLoad != nil {
		p.unwatchLoad()
		p.unwatchLoad = nil
	}
	if p.Runtime != nil {
		err := p.Runtime.Close()
		p.Runtime = nil
		return err
	}
	return nil
}

// EnsureJS starts the page's JavaScript runtime and runs the DOM/BOM prelude
// if it has not been started yet.
func (p *Page) EnsureJS() error {
	if p.Runtime != nil {
		return nil
	}
	var engine *v8.Settings
	if p.store != nil {
		if s, ok, err := settings.ForPackage[v8.Settings](p.store, v8.SettingsPackage).Get(p.ctxOrBG(), v8.SettingsKey); err == nil && ok {
			engine = &s
		}
	}
	var start time.Time
	if p.came != nil {
		start = p.came.begun
	}
	rt, err := js.New(js.Options{
		Context:     p.ctxOrBG(),
		Start:       start,
		Engine:      engine,
		ScriptCache: p.scriptCache,
		Virtual:     !p.wallClock,
		OnPost:      p.onUpdate,
		Console:     p.addConsole,
		Insecure:    !p.secure,
		Shares:      p.isolation.shares(p.origin),
		Trace:       p.trace,
	})
	if err != nil {
		return err
	}
	rt.DocumentURL = p.Address()
	if p.wallClock {
		rt.TaskTimeout = 0 // as in Chromium: who sees the page can end it
	}
	rt.Notice = p.AddConsole
	rt.Deprecated = func(name string) { p.deprecated(name, nil) }
	rt.Warned = p.warn
	rt.OnSharing = p.sharingIssue
	p.Runtime = rt
	root := p // whose developer tools show the scripts of all frames
	for root.frameOf != nil {
		root = root.frameOf
	}
	if root.numbers == nil {
		root.numbers = &v8.Numbers{}
	}
	rt.V8().CountWith(root.numbers)
	if p.emu.Emulation != nil {
		p.emu.puts(rt)
	}
	p.slowsDown()
	p.JSDOM = js.BindDOM(rt, p.Doc, p)
	rt.Near = p.near
	rt.MayGoTo = p.mayGiveScript
	if p.fetcher.Debug().On() {
		rt.Threw = p.logThrown
	}
	if p.place != nil {
		p.place.holds(p, p.place.parent == nil)
		p.place.appears()
	}
	rt.SetPictures(p.canvasSource)
	rt.SetFonts(func() *skia.Fonts { return p.fonts })
	if p.cookies == nil {
		p.cookies = map[string]string{}
	}
	if p.localStorage == nil {
		p.localStorage = map[string]string{}
	}
	if p.store != nil && p.storageKey() != "" {
		if m, err := p.store.WebStorageList(p.ctxOrBG(), p.storageKey()); err == nil {
			p.localStorage = m
		}
	}
	if p.sessionStorage == nil {
		p.sessionStorage = map[string]map[string]string{}
	}
	if p.broadcast != nil {
		p.broadcast.Register(p)
	}
	if p.viewportW <= 0 {
		p.viewportW = DefaultViewport
	}
	if p.viewportH <= 0 {
		p.viewportH = 600
	}
	if err := rt.Register("__host", p.hostCall); err != nil {
		rt.Close()
		p.Runtime = nil
		return err
	}
	rt.Idle = func() bool {
		if !p.motions.heard || !p.stylesDirty || p.Styles == nil {
			return false
		}
		p.settleStyles(nil)
		return true
	}
	if err := rt.RunPrelude(); err != nil {
		rt.Close()
		p.Runtime = nil
		return err
	}
	p.inbox.start(p, rt)
	p.traceMotions(p.trace.On() != nil)
	p.restrictEval()
	if p.hidden {
		_, _ = rt.Call("__setHidden", true, false)
	} else {
		_, _ = rt.Call("__timeVisible", "visible", 0)
	}
	if p.unfocused {
		_, _ = rt.Call("__pageFocus", false, false)
	}
	p.setBreaks(Breaks{})
	if len(p.warns) > 0 {
		p.setWarns()
	}
	p.tellArrival(p.arrival)
	p.tellMissed()
	rt.OnLong = func(begun, took float64) {
		_, _ = rt.Call("__longTask", begun, took)
	}
	if err := errors.Join(p.startMedia(), p.startCodecs()); err != nil {
		rt.Close()
		p.Runtime = nil
		return err
	}
	if p.motions.missed {
		p.stylesDirty = true // to begin them, after the scripts that listen for it
	}
	if p.prepare != nil {
		if err := p.prepare(p); err != nil {
			rt.Close()
			p.Runtime = nil
			return err
		}
	}
	rt.EndNatives()
	if p.trace == nil || p.self != nil || p.trace.Outermost() {
		fetch.Begins(p.ctxOrBG(), rt)
	}
	// From here on: the engine's own start is not to be cut off, and a load that
	// was stopped before has no script to end.
	if load := p.loading(); load.Err() == nil {
		p.unwatchLoad = context.AfterFunc(load, rt.StopScript)
	}
	if p.inspected != nil {
		p.inspected.begins(p.loading(), p)
	}
	if p.shownBy.page != nil {
		p.engineCame()
	}
	// Those of the developer tools, which have given the scripts their bindings by now.
	p.firsts, p.readsFirsts = fetch.FirstScripts(p.ctxOrBG()), true
	if p.inspected != nil || p.loaded || p.turn == nil && p.onBegins == nil {
		p.runFirsts()
	} // else runDocumentScripts does, once it has told of p
	return nil
}

// AwaitsFirsts reports whether p has its engine but has yet to look for the scripts that
// the developer tools want to run before its own, as while a client holds it at its start.
func (p *Page) AwaitsFirsts() bool { return p.Runtime != nil && !p.readsFirsts }

// runFirsts runs what the developer tools want to run before the document's scripts.
func (p *Page) runFirsts() {
	l := p.firsts
	p.firsts = nil
	if len(l) > 0 && !p.loaded && (p.turn != nil || p.onBegins != nil) { // for them the document is still to come
		_, _ = p.Runtime.Call("__setReadyState", "loading", p.noJS)
		if all := p.Doc.Children; len(all) > 0 {
			p.Doc.Children = nil
			for _, n := range all {
				n.Parent = nil
			}
			defer p.JSDOM.ParsedPiece(dom.Piece{Parent: p.Doc, Kids: all})
		}
	}
	for _, f := range l {
		if f.Run != nil && f.Run(p.Runtime) {
			continue
		}
		if err := p.Runtime.Eval(f.Source, ""); err != nil {
			p.AddConsole("error", err.Error())
		}
	}
}

// Eval runs src in the page's JavaScript runtime and refreshes styles if the DOM changed.
func (p *Page) Eval(src, name string) error {
	if err := p.EnsureJS(); err != nil {
		return err
	}
	err := p.Runtime.Eval(src, name)
	if err != nil {
		p.JSErrors = append(p.JSErrors, err)
	}
	p.FlushCanvases()
	if p.stylesDirty {
		p.RefreshStyles()
	}
	return err
}

// EvalV8 executes JavaScript directly on the page's pure-Go 4-tier V8 pipeline
// (Ignition -> Sparkplug -> Maglev -> Turboshaft).
func (p *Page) EvalV8(ctx context.Context, src string) (string, error) {
	if err := p.EnsureJS(); err != nil {
		return "", err
	}
	val, err := p.Runtime.EvalV8(ctx, src)
	if err != nil {
		return "", err
	}
	return val.ToString(), nil
}

// V8Stats returns a formatted summary of the page's 4-tier V8 pipeline.
func (p *Page) V8Stats() string {
	if p.Runtime == nil {
		return "V8 4-tier pipeline: not initialized"
	}
	return p.Runtime.V8Stats().Format()
}

// EvalConsole executes a DevTools console expression, logs both the input and
// formatted output (or error) to the page's console, and refreshes styles if mutated.
// Commands prefixed with ":v8 " run directly on the pure-Go 4-tier V8 pipeline,
// and ":v8stats" prints live tiering, OSR, deopt, and ARM64/AMD64 codegen stats.
func (p *Page) EvalConsole(expr string) (string, error) {
	p.AddConsole("eval", expr)
	if err := p.EnsureJS(); err != nil {
		p.AddConsole("error", err.Error())
		return "", err
	}
	trimmed := strings.TrimSpace(expr)
	if trimmed == ":v8stats" {
		out := p.V8Stats()
		p.AddConsole("result", out)
		return out, nil
	}
	if strings.HasPrefix(trimmed, ":v8 ") {
		out, err := p.EvalV8(context.Background(), strings.TrimSpace(trimmed[4:]))
		if err != nil {
			p.AddConsole("error", err.Error())
			return "", err
		}
		p.AddConsole("result", out)
		return out, nil
	}
	p.Runtime.AllowEval(true) // the page's policy is not for the person at the console
	p.Runtime.NeedTrust(p.csp.TrustedTypes(), true)
	val, err := p.Runtime.EvalValue(expr, "devtools-console")
	p.restrictEval()
	if err != nil {
		p.JSErrors = append(p.JSErrors, err)
		return "", err
	}
	p.AddConsole("result", val)
	if p.stylesDirty {
		p.RefreshStyles()
	}
	return val, nil
}

// SetColorScheme switches prefers-color-scheme: dark|light for this page,
// recomputes styles, and notifies live window.matchMedia listeners.
func (p *Page) SetColorScheme(dark bool) {
	if p == nil {
		return
	}
	p.darkMode = dark
	p.darkModeSet = true
	p.tellScreen()
	if p.styler != nil {
		p.styler.SetDarkMode(dark)
	}
	p.stylesDirty = true
	p.boxDirty = true
	p.frameDirty = true
	if p.Doc != nil && p.Styles != nil {
		p.RefreshStyles()
	}
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__notifyMediaChange")
	}
	p.mediaIsOther()
}

// DarkMode reports whether prefers-color-scheme: dark is active for this page.
func (p *Page) DarkMode() bool {
	if p == nil {
		return false
	}
	if p.emu.media != nil {
		if v := p.emu.media.Is["prefers-color-scheme"]; v != "" {
			return v == "dark"
		}
	}
	if p.darkModeSet {
		return p.darkMode
	}
	return css.DarkMode()
}

// InvalidateSheets forces stylesheets to be re-parsed (e.g. after toggling Dark Mode).
func (p *Page) InvalidateSheets() {
	if p == nil {
		return
	}
	p.stylesDirty = true
	p.boxDirty = true
	p.frameDirty = true
	p.styler = nil
}

// useScreen readies the page to be styled or laid out for what it is shown on.
func (p *Page) useScreen() {
	p.fonts.SetPixelRatio(p.PixelRatio())
	p.Doc.Scrolled = p.scrollY
	if p.styler != nil {
		p.styler.SetScreen(p.screen())
	}
}

// RefreshStyles recomputes CSS styles from current <style> and <link> elements.
func (p *Page) RefreshStyles() {
	for range roomTries {
		p.refreshStyles()
		if p.boxDirty || p.lastBox == nil || !p.fitContainers(p.lastBox) {
			return
		}
	}
}

// roomTries is how often the styles and the layout that depend on each other
// through container queries are done over, one container in another at most.
const roomTries = 5

// fitContainers tells the styles how much room root has in the containers. It
// reports whether some depend on it and have to be done again.
func (p *Page) fitContainers(root *layout.Box) bool {
	if p.styler == nil || root == nil || root == p.fitted && !p.refit || len(p.styler.Containers()) == 0 {
		return false
	}
	p.fitted, p.refit = root, false
	at := layout.BoxesOf(root, p.styler.Containers())
	return p.styler.Fit(func(n *dom.Node) (w, h float64, ok bool) {
		b := at[n]
		if b == nil || b.Style != nil && !css.HoldsSize(b.Style.Display) {
			return 0, 0, false
		}
		return b.ContentW, b.ContentH, true
	})
}

func (p *Page) refreshStyles() {
	p.tellWatchers()
	p.lookAround()
	if p.sheets.checked {
		p.checkEnv() // no change of the document says so
	} else {
		p.checkSheets()
	}
	if p.styler == nil || p.sheets.dirty || p.sheets.quirky != quirky(p.Doc) {
		p.loadSheets()
	}
	p.useScreen()
	styled, elements := p.traceStyles(), 0
	defer func() { styled(elements) }()
	p.styler.SetDarkMode(p.DarkMode())
	if p.styler.Uses(dom.Valid | dom.Invalid) {
		forms.Mark(p.Doc)
	}
	res := p.styler.Update(p.Doc)
	p.logWork(debuglog.Style, res.Elements)
	p.Styles = p.styler.Styles
	p.stylesDirty = false
	p.tellSheets()
	if p.lights.any && res.Elements > 0 {
		p.LightsChanged()
	}
	p.motions.follow.styled = p.motions.follow.styled || res.Elements > 0
	turned := slices.ContainsFunc(res.Turned, func(mv css.Move) bool { // by a style, not by an animation
		return p.motions.of[mover{mv.Node, ""}] == nil
	})
	if p.startMotions(res.Moves) {
		more := p.styler.Update(p.Doc)
		p.Styles = p.styler.Styles
		res.Changed = append(res.Changed, more.Changed...)
		res.Turned = append(res.Turned, more.Turned...)
		res.Recolored = append(res.Recolored, more.Recolored...)
		res.Drawn = append(res.Drawn, more.Drawn...)
		res.Layout = res.Layout || more.Layout
		res.Resized = append(res.Resized, more.Resized...)
		res.Nodes = append(res.Nodes, more.Nodes...)
		res.Elements += more.Elements
	}
	if len(res.Moves) > 0 {
		p.beginMotions()
	}
	if elements = res.Elements; p.trace.On() != nil || p.trace.Measured() { // the layout that may follow isn't a part of it
		styled(elements)
		styled = func(int) {}
	}
	restyled := res.Elements > 0
	if restyled {
		for _, fn := range p.sheets.styled {
			(*fn)()
		}
	}
	p.addTexts(&res)
	p.addKids(&res)
	if !restyled && len(res.Resized) == 0 {
		return
	}
	around := p.look(&res)
	if around == nil && p.motions.shown && !p.frameDirty && !p.boxDirty {
		p.noteDirty("restyle:look")
	}
	p.svgsDirty = p.svgsDirty || restyled
	p.attachStyleImages(res.Changed)
	p.loadStyleImages(res.Nodes)
	if !p.boxDirty && p.lastBox != nil && !p.darkens() && (!res.Layout || p.layoutAround(&res, around)) {
		// Only paint changed (a background, an opacity), or what is around it
		// is laid out: keep the layout.
		rebindBoxStyles(p.lastBox, p.Styles)
		p.underStale = p.underStale || turned
		p.retransform(res.Turned)
		p.recolor(res.Recolored)
		dirty, why := p.frameDirty, p.dirtyWhy
		if all := p.redraw(res.Drawn); !all && !p.boxDirty {
			p.frameDirty, p.dirtyWhy = dirty, why
		}
		if !p.repaint(around) {
			p.noteDirty("restyle:repaint")
			p.frameDirty = true
		}
		return
	}
	if res.Layout {
		p.noteDirty("restyle:layout")
	} else {
		p.noteDirty("restyle:box")
	}
	p.boxDirty, p.frameDirty = true, true
}

// addTexts adds the elements that have other text to those to lay out again.
func (p *Page) addTexts(res *css.Result) {
	texts := p.retexted
	p.retexted = nil
	for _, n := range texts {
		st := p.Styles[n]
		if st == nil || p.boxDirty || slices.ContainsFunc(res.Resized, func(m css.Move) bool { return m.Node == n }) {
			p.boxDirty = p.boxDirty || st == nil
			continue
		}
		if st.Display == "none" {
			continue
		}
		res.Layout = true
		res.Resized = append(res.Resized, css.Move{Node: n, Old: st, New: st})
	}
}

// addKids adds the elements that have other children to those to lay out again, instead
// of the children that are new.
func (p *Page) addKids(res *css.Result) {
	in := p.rekidded
	p.rekidded = nil
	if len(in) == 0 || p.boxDirty {
		return
	}
	res.Resized = slices.DeleteFunc(res.Resized, func(m css.Move) bool {
		if m.Old != nil {
			return false
		}
		p.boxDirty = p.boxDirty || m.New.Counts()
		for n := m.Node.Up(); n != nil; n = n.Up() {
			if slices.Contains(in, n) {
				return true
			}
		}
		return false
	})
	for _, n := range in {
		st := p.Styles[n]
		if st == nil {
			if p.inDocument(n) {
				p.boxDirty = true
			}
			continue
		}
		res.Layout = true
		res.Resized = append(res.Resized, css.Move{Node: n, Old: st, New: st})
	}
}

func svgHasDrawableShapes(n *dom.Node) bool {
	if n == nil {
		return false
	}
	for _, c := range n.Children {
		if c.Type != dom.TypeElement {
			continue
		}
		switch strings.ToLower(c.Tag) {
		case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "text", "use", "image":
			return true
		case "defs", "symbol", "clippath", "mask", "title", "desc", "metadata", "style":
			continue
		default:
			if svgHasDrawableShapes(c) {
				return true
			}
		}
	}
	return false
}

// svgTag is "text" for the elements whose letters are drawn.
func svgTag(tag string) string {
	if tag == "tspan" || tag == "textPath" {
		return "text"
	}
	return tag
}

// viewBoxSize is the size of the drawing in n in its own units.
func viewBoxSize(n *dom.Node) (w, h float64) {
	if f := strings.Fields(strings.ReplaceAll(n.Get("viewBox"), ",", " ")); len(f) == 4 {
		w, _ = strconv.ParseFloat(f[2], 64)
		h, _ = strconv.ParseFloat(f[3], 64)
		return w, h
	}
	w, _ = strconv.ParseFloat(strings.TrimSuffix(n.Get("width"), "px"), 64)
	h, _ = strconv.ParseFloat(strings.TrimSuffix(n.Get("height"), "px"), 64)
	return w, h
}

// svgOwnStyle is the style attribute text without what is written of st, which
// has the values that show now.
func svgOwnStyle(text string, st *css.Style, sides map[string]string) string {
	var out []string
	for _, d := range strings.Split(text, ";") {
		name, _, _ := strings.Cut(d, ":")
		switch name = strings.ToLower(strings.TrimSpace(name)); {
		case sides[name] != "", name == "opacity", name == "transform", css.SVGAttr(name) && st.SVG.Get(name) != "":
		default:
			out = append(out, d)
		}
	}
	return strings.Join(out, ";")
}

// serializeSVGWithUses writes n as a document of its own, with what the page's
// styles make of its shapes.
func serializeSVGWithUses(n *dom.Node, defs map[string]*dom.Node, styles map[*dom.Node]*css.Style, styler *css.Styler, own func(n *dom.Node) string, picture func(n *dom.Node) string) string {
	var b strings.Builder
	attr := func(name, value string) {
		b.WriteByte(' ')
		b.WriteString(name)
		b.WriteString(`="`)
		b.WriteString(strings.ReplaceAll(value, `"`, "&quot;"))
		b.WriteByte('"')
	}
	var filters []css.Filter
	// look writes what st, the style of cur, sets apart from what it inherits.
	look := func(cur *dom.Node, st, above *css.Style) {
		var from *css.SVGStyle
		if above != nil {
			from = above.SVG
		}
		st.SVG.Each(func(name, v string) {
			ink := v == "currentcolor" && above != nil && st.Color != above.Color
			if cur != n && v == from.Get(name) && cur.Get(name) == "" && !ink {
				return // it inherits it
			}
			if root := styles[n]; v == "currentcolor" && root != nil && st.Color != root.Color {
				v = fmt.Sprintf("rgba(%d,%d,%d,%g)", st.Color.R, st.Color.G, st.Color.B, float64(st.Color.A)/255)
			}
			attr(name, v)
		})
		if cur != n && st.Opacity != 1 {
			attr("opacity", strconv.FormatFloat(st.Opacity, 'g', -1, 64))
		}
		if cur != n && st.Filters != nil {
			attr("filter", strings.ReplaceAll(css.FilterText(st.Filters), `"`, "'"))
			filters = append(filters, st.Filters...)
		}
	}
	// user is the <use> that shows an <svg> or a <symbol>, which goes by its size.
	// parent is the style of what cur is in there, nil if cur is where it stands.
	var write func(cur *dom.Node, depth int, user *dom.Node, parent *css.Style)
	write = func(cur *dom.Node, depth int, user *dom.Node, parent *css.Style) {
		if cur == nil || depth > 8 {
			return
		}
		switch cur.Type {
		case dom.TypeText:
			b.WriteString(cur.Text)
			return
		case dom.TypeElement:
			st, above := styles[cur], parent
			if parent != nil {
				if as := styler.Beneath(cur, parent); as != nil {
					st = as
				}
			} else {
				above = styles[cur.Parent]
			}
			if cur != n && user == nil && st != nil && st.Display == "none" && cur.Tag != "defs" && cur.Tag != "symbol" {
				return
			}
			if cur.Tag == "use" {
				href := cur.Get("href")
				if href == "" {
					href = cur.Get("xlink:href")
				}
				if strings.HasPrefix(href, "#") {
					if target := defs[href[1:]]; target != nil {
						tr := cur.Get("transform")
						if x, y := cur.Get("x"), cur.Get("y"); x != "" || y != "" {
							tr += " translate(" + cmp.Or(x, "0") + "," + cmp.Or(y, "0") + ")"
						}
						b.WriteString("<g")
						if tr != "" {
							attr("transform", tr)
						}
						in := st
						if st != nil {
							look(cur, st, above)
						} else {
							in = styles[n]
						}
						b.WriteByte('>')
						write(target, depth+1, cur, in)
						b.WriteString("</g>")
					}
				}
				return
			}
			tag := cur.Tag
			if user != nil && tag == "symbol" {
				tag = "svg"
			}
			b.WriteByte('<')
			b.WriteString(tag)
			if user != nil && tag == "svg" {
				for _, k := range [2]string{"width", "height"} {
					if v := cmp.Or(user.Get(k), cur.Get(k)); v != "" && (user.HasAttr(k) || cur.Tag == "svg") {
						attr(k, v)
					}
				}
			}
			// If this is the root <svg> without a viewBox and contains a <use> pointing
			// to a <symbol viewBox="...">, inherit that viewBox.
			if cur == n && cur.Get("viewbox") == "" && cur.Get("viewBox") == "" {
				var findUseVB func(*dom.Node) string
				findUseVB = func(x *dom.Node) string {
					for _, ch := range x.Children {
						if ch.Type != dom.TypeElement {
							continue
						}
						if ch.Tag == "use" && !ch.HasAttr("width") && !ch.HasAttr("height") {
							h := ch.Get("href")
							if h == "" {
								h = ch.Get("xlink:href")
							}
							if strings.HasPrefix(h, "#") {
								if t := defs[h[1:]]; t != nil {
									if vb := t.Get("viewbox"); vb != "" {
										return vb
									}
									if vb := t.Get("viewBox"); vb != "" {
										return vb
									}
								}
							}
						}
						if vb := findUseVB(ch); vb != "" {
							return vb
						}
					}
					return ""
				}
				vb := findUseVB(cur)
				if vb == "" && styles[n].Zoomed() != 1 { // what is in it grows, too
					w, werr := strconv.ParseFloat(cur.Get("width"), 64)
					h, herr := strconv.ParseFloat(cur.Get("height"), 64)
					if werr == nil && herr == nil {
						vb = fmt.Sprintf("0 0 %g %g", w, h)
					}
				}
				if vb != "" {
					b.WriteString(` viewBox="`)
					b.WriteString(vb)
					b.WriteByte('"')
				}
			}

			sides := map[string]string{}
			styler.ShapeSides(cur, st, func(name, v string) {
				sides[name] = v
				attr(name, strings.TrimSuffix(v, "px"))
			})
			shows := ""
			if isSVGPicture(cur) {
				if shows = picture(cur); shows != "" {
					attr("href", shows)
				}
			}
			for _, k := range slices.Sorted(maps.Keys(cur.Attr)) {
				if sides[k] != "" {
					continue
				}
				if shows != "" && (k == "href" || k == "xlink:href") {
					continue
				}
				if k == "transform" && cur != n && st != nil && st.Transform != "" {
					continue
				}
				if k == "opacity" && st != nil && st.Opacity != 1 && cur != n {
					continue // a rule or an animation says otherwise
				}
				if k == "filter" && st != nil && cur != n {
					continue // written below
				}
				if user != nil && tag == "svg" && (k == "width" || k == "height") {
					continue // written above
				}
				if st != nil && svgTag(cur.Tag) == "text" && strings.HasPrefix(k, "font-") {
					continue // written below
				}
				if k == "style" && st != nil {
					attr(k, svgOwnStyle(own(cur), st, sides))
					continue
				}
				if st == nil || !css.SVGAttr(k) || st.SVG.Get(k) == "" { // nothing is styled in what isn't shown
					attr(k, cur.Attr[k])
				}
			}
			if st != nil {
				look(cur, st, above)
				if cur != n && st.Transform != "" {
					if m, ok := svgTurn(n, st); ok {
						attr("transform", m.String())
					}
				}
				if svgTag(cur.Tag) == "text" {
					attr("font-size", strconv.FormatFloat(st.FontSize, 'g', -1, 64))
					attr("font-family", st.FontFamily)
					attr("font-weight", strconv.Itoa(st.FontWeight))
					attr("font-style", st.FontStyle)
				}
			}
			b.WriteByte('>')
			for _, ch := range cur.Children {
				var in *css.Style
				if parent != nil {
					in = st
				}
				write(ch, depth+1, nil, in)
			}
			b.WriteString("</")
			b.WriteString(tag)
			b.WriteByte('>')
		}
	}
	write(n, 0, nil, nil)
	// Filters can stand in another drawing.
	root := n
	for root.Parent != nil {
		root = root.Parent
	}
	out, had := b.String(), map[string]bool{}
	for _, f := range filters {
		id, ok := strings.CutPrefix(f.URL, "#")
		if !ok || had[id] || n.ByID(id) != nil {
			continue
		}
		had[id] = true
		if by := root.ByID(id); by != nil && by.Tag == "filter" {
			b.Reset()
			write(by, 0, nil, nil)
			if end := strings.LastIndex(out, "</"); end >= 0 {
				out = out[:end] + "<defs>" + b.String() + "</defs>" + out[end:]
			}
		}
	}
	return out
}

// svgState is what the picture made of an inline <svg> depends on.
type svgState struct {
	spills bool   // it shows what is outside of its box
	hash   uint64 // of the elements and attributes
	color  color.NRGBA
	w, h   float64
	slow   bool // it took too long to draw to be seen to move
}

var svgSeed = maphash.MakeSeed()

// hashSVG hashes an svg's markup and the styles of it without building it, and reports whether it
// has a <use>, whose target is elsewhere.
func hashSVG(n *dom.Node, styles map[*dom.Node]*css.Style, styler *css.Styler, picture func(n *dom.Node) image.Image) (hash uint64, uses bool) {
	hash = maphash.String(svgSeed, n.Tag) + maphash.String(svgSeed, n.Text)*3
	if isSVGPicture(n) {
		if img := picture(n); img != nil {
			hash += maphash.Comparable(svgSeed, img) * 43
		}
	}
	for k, v := range n.Attr {
		hash += maphash.String(svgSeed, k)*31 ^ maphash.String(svgSeed, v)
	}
	if st := styles[n]; st != nil && st.Transform != "" {
		hash += maphash.String(svgSeed, st.Transform)*41 ^ maphash.String(svgSeed, st.TransformOrigin)
	}
	if st := styles[n]; st != nil {
		st.SVG.Each(func(name, v string) {
			hash += maphash.String(svgSeed, name)*37 ^ maphash.String(svgSeed, v)
		})
		styler.ShapeSides(n, st, func(name, v string) {
			hash += maphash.String(svgSeed, name)*47 ^ maphash.String(svgSeed, v)
		})
		c := st.Color
		hash = hash*31 + uint64(c.R)<<24 + uint64(c.G)<<16 + uint64(c.B)<<8 + uint64(c.A)
		hash = hash*31 + math.Float64bits(st.Opacity)
		if st.Filters != nil {
			hash = hash*31 + maphash.String(svgSeed, css.FilterText(st.Filters))
		}
		if svgTag(n.Tag) == "text" {
			hash = hash*31 + math.Float64bits(st.FontSize) + uint64(st.FontWeight)
			hash = hash*31 + maphash.String(svgSeed, st.FontFamily)*3 + maphash.String(svgSeed, st.FontStyle)
		}
		if st.Display == "none" {
			hash++
		}
	}
	uses = n.Tag == "use"
	for _, c := range n.Children {
		h, u := hashSVG(c, styles, styler, picture)
		hash = hash*1099511628211 + h
		uses = uses || u
	}
	return hash, uses
}

// syncInlineSVGs rasterizes visible inline <svg> elements into p.Replaced using
// each element's computed CSS color for fill="currentColor", caching by markup+color.
// With of, only those are looked at.
func (p *Page) syncInlineSVGs(of ...*dom.Node) {
	if p == nil || p.Doc == nil || p.Replaced == nil {
		return
	}
	if p.svgCache == nil {
		p.svgCache = map[*dom.Node]svgState{}
	}
	if of == nil {
		p.svgsDirty = false
	}
	// SVG symbol and def targets by id, for <use href="#id">; collected when
	// the first svg with a <use> has changed.
	var defs map[string]*dom.Node
	var collectDefs func(*dom.Node)
	collectDefs = func(n *dom.Node) {
		if n == nil {
			return
		}
		if n.Type == dom.TypeElement {
			if id := n.Get("id"); id != "" {
				switch n.Tag {
				case "symbol", "g", "path", "rect", "circle", "ellipse", "polygon", "svg":
					defs[id] = n
				}
			}
		}
		for _, c := range n.Children {
			collectDefs(c)
		}
		if n.ShadowRoot != nil {
			collectDefs(n.ShadowRoot)
		}
	}

	p.svgUses = false
	draw := func(n *dom.Node) {
		_, uses := p.drawSVG(n, of != nil, func() map[string]*dom.Node {
			if defs == nil {
				defs = map[string]*dom.Node{}
				collectDefs(p.Doc)
			}
			return defs
		})
		p.svgUses = p.svgUses || uses
	}
	if of != nil {
		for _, n := range of {
			draw(n)
		}
		return
	}
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil {
			return
		}
		p.meetMedia(n)
		if n.Type == dom.TypeElement && n.Tag == "svg" {
			draw(n)
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
		if n.ShadowRoot != nil {
			walk(n.ShadowRoot)
		}
	}
	walk(p.Doc)
}

// drawSVG makes the picture of the inline <svg> n, if it isn't the one that
// it has. With again it changes often. uses reports whether it has a <use>, whose targets are in defs.
func (p *Page) drawSVG(n *dom.Node, again bool, defs func() map[string]*dom.Node) (drawn, uses bool) {
	st := p.Styles[n]
	if st != nil && st.Display == "none" || p.Replaced[n] == nil && !svgHasDrawableShapes(n) {
		return false, false
	}
	curColor := color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	targetW, targetH := 0.0, 0.0
	if st != nil {
		curColor = st.Color
		if st.Width.Unit != css.UnitAuto && st.Width.Unit != css.UnitPercent {
			if v, ok := css.Resolve(st.Width, st.FontSize, 0); ok && v > 0 {
				targetW = v
			}
		}
		if st.Height.Unit != css.UnitAuto && st.Height.Unit != css.UnitPercent {
			if v, ok := css.Resolve(st.Height, st.FontSize, 0); ok && v > 0 {
				targetH = v
			}
		}
	}
	if n.Parent != nil && n.Parent.Type == dom.TypeDocument { // it fills the window
		if targetW == 0 && !n.HasAttr("width") {
			targetW = p.viewportW
		}
		if targetH == 0 && !n.HasAttr("height") {
			targetH = p.viewportH
		}
	}
	hash, uses := hashSVG(n, p.Styles, p.styler, p.svgPicture)
	seen := svgState{hash: hash, color: curColor, w: targetW, h: targetH, spills: st != nil && st.OverflowX == "visible" && st.OverflowY == "visible"}
	if seen.slow = p.svgCache[n].slow; p.svgCache[n] == seen && !uses {
		return false, uses
	}
	var of map[string]*dom.Node
	if uses {
		of = defs()
	}
	var pictures map[string]image.Image
	markup := serializeSVGWithUses(n, of, p.Styles, p.styler, p.InlineStyle, func(n *dom.Node) string {
		img := p.svgPicture(n)
		if img == nil {
			return ""
		}
		if pictures == nil {
			pictures = map[string]image.Image{}
		}
		name := fmt.Sprintf("picture:%d", len(pictures))
		pictures[name] = img
		return name
	})
	if uses {
		seen.hash = maphash.String(svgSeed, markup)
		for name, img := range pictures {
			seen.hash += maphash.String(svgSeed, name) ^ maphash.Comparable(svgSeed, img)
		}
		if p.svgCache[n] == seen {
			return false, uses
		}
	}
	was := p.Replaced[n]
	old, _ := was.(*skia.SVG)
	if s := p.svgCache[n]; s.w != targetW || s.h != targetH || !again {
		old = nil
	}
	var img *skia.SVG
	var err error
	begun := time.Now()
	if old != nil {
		img, err = old.Redrawn([]byte(markup), curColor, pictures)
	} else {
		img, err = p.fonts.NewSVG([]byte(markup), curColor, targetW, targetH, pictures)
	}
	if err != nil {
		return false, uses
	}
	seen.slow = time.Since(begun) > slowPicture
	img.Spills = seen.spills
	p.Replaced[n] = img
	p.svgCache[n] = seen
	p.noteDirty("svg")
	p.frameDirty = true
	if was == nil || p.boxDirty || p.lastBox == nil || was.Bounds() != img.Bounds() || !layout.Repicture(p.lastBox, was, img) {
		p.boxDirty = true
	}
	return true, uses
}

// isSharedSVGNode reports whether n belongs to an SVG element or subtree that
// may be referenced by <use> elsewhere in the document.
func isSharedSVGNode(n *dom.Node) bool {
	for root := n; root != nil && (root.Tag != "svg" || root.Parent != nil && root.Parent.NS == "svg"); root = root.Parent {
		if root.Get("id") != "" || root.Tag == "symbol" || root.Tag == "defs" {
			return true
		}
	}
	return false
}

// redraw makes the svg pictures anew that these elements are in. It reports
// whether all inline SVGs had to be redrawn.
func (p *Page) redraw(nodes []*dom.Node) (all bool) {
	var of []*dom.Node
	for _, n := range nodes {
		root, shared := n, false
		for ; root.Tag != "svg" || root.Parent != nil && root.Parent.NS == "svg"; root = root.Parent {
			shared = shared || root.Get("id") != "" || root.Tag == "symbol" || root.Tag == "defs"
			if root.Parent == nil {
				break
			}
		}
		if shared && p.svgUses { // others may show it too
			p.syncInlineSVGs()
			return true
		}
		if root.Tag == "svg" && !slices.Contains(of, root) {
			of = append(of, root)
		}
	}
	if len(of) > 0 {
		uses := p.svgUses
		p.syncInlineSVGs(of...)
		p.svgUses = uses
	}
	return false
}

// rebindBoxStyles points a kept layout at the new styles.
// styleIn is the style of n, which can stand for a ::before, ::after or ::backdrop.
func styleIn(styles map[*dom.Node]*css.Style, n *dom.Node) *css.Style {
	if n.Tag == "::before" || n.Tag == "::after" || n.Tag == "::backdrop" {
		return styles[n.Parent].Part(n.Tag)
	}
	return styles[n]
}

func rebindBoxStyles(b *layout.Box, styles map[*dom.Node]*css.Style) {
	if b == nil {
		return
	}
	if b.Node != nil {
		if st := styleIn(styles, b.Node); st != nil {
			b.Style = st
		}
	}
	for i := range b.Lines {
		for j := range b.Lines[i].Inlines {
			if in := &b.Lines[i].Inlines[j]; in.Node != nil {
				if st := styleIn(styles, in.Node); st != nil {
					in.Style = st
				}
			}
		}
		for j := range b.Lines[i].Runs {
			r := &b.Lines[i].Runs[j]
			if r.Style != nil && r.Node != nil {
				if st := styleIn(styles, r.Node); st != nil {
					r.Style = st
				}
			}
			rebindBoxStyles(r.Box, styles)
		}
	}
	for _, c := range b.Children {
		rebindBoxStyles(c, styles)
	}
}

func (p *Page) runDocumentScripts(ctx context.Context, live func(*Page) func(func()) bool, settle time.Duration, staticIframes ...[]*dom.Node) (failed error) {
	if p.Live() { // the first part of the document had no script
		var err error
		if !p.take(func() {
			if err = p.EnsureJS(); err == nil && p.onBegins != nil {
				p.onBegins(p)
			}
			if err == nil {
				p.runFirsts()
			}
		}) {
			return ctx.Err()
		} else if err != nil {
			return err
		}
	} else {
		if err := p.EnsureJS(); err != nil {
			return err
		}
		if p.turn != nil && !p.turn(p.engineCame) {
			return ctx.Err()
		}
		p.ctx, p.onLive = ctx, live
		if p.onBegins != nil {
			p.begun = p.onBegins(p)
			defer func() { p.toOwner(failed == nil && ctx.Err() == nil) }() // it comes as the result of the load, as one with an error does
		}
		if !p.take(p.runFirsts) {
			return ctx.Err()
		}
	}
	var scripts []*dom.Node
	p.wholeDoc(func(n *dom.Node) {
		if isExecutableScript(n) && !p.noJS {
			scripts = append(scripts, n)
		}
	})
	// Fetch every external script in parallel up front unless LoadHTMLWithOptions
	// already kicked off script prefetching alongside stylesheets.
	if p.scriptPrefetch == nil {
		p.scriptPrefetch = p.prefetchScripts(scripts)
		defer func() {
			p.take(func() { p.scriptPrefetch = nil })
		}()
	}
	defer p.take(func() { p.parserScripts = nil })
	if !p.runScripts(ctx, scripts, staticIframes...) {
		return ctx.Err()
	}
	p.goLive()
	if p.turn != nil {
		return p.settleInTurn(ctx, settle)
	}
	settle, wait := settleTimes(settle)
	if p.steered() { // its window lets time pass
	} else if p.wallClock {
		p.settleAlone(ctx, settle, wait)
	} else {
		_ = p.Runtime.Settle(ctx, settle, wait)
	}
	p.scriptsSettled()
	return nil
}

func settleTimes(settle time.Duration) (limit, wait time.Duration) {
	if settle <= 0 {
		settle = 150 * time.Millisecond
	}
	return settle, max(10*time.Second, settle*2)
}

// settleInTurn lets the page settle on the goroutine of the page around this one,
// whose scripts they can use, piece by piece so as not to hold that up. This
// goroutine does the waiting.
func (p *Page) settleInTurn(ctx context.Context, settle time.Duration) error {
	var s *js.Settling
	if !p.turn(func() {
		s = p.Runtime.Settling(settleTimes(settle))
	}) {
		return ctx.Err()
	}
	for done := false; !done; {
		var sleep time.Duration
		var err error
		if !p.turn(func() {
			s.Hidden = p.hidden
			done, sleep, err = s.Step(ctx, tickBudget)
			// Whoever has the page around it runs its tasks from then on, and may be left
			// and kept for Back.
			done = done || p.wallClock && p.loadEnded && p.Live() || p.steered()
		}) || err != nil {
			return ctx.Err()
		}
		if !done && sleep > 0 {
			select {
			case <-time.After(min(sleep, 10*time.Millisecond)):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	p.turn(p.scriptsSettled)
	return nil
}

// take does something to the page while it is loading, on the goroutine that has
// it. It reports false if the page is to go before that.
func (p *Page) take(do func()) bool {
	if p.turn != nil {
		return p.turn(do)
	}
	do()
	return true
}

func (p *Page) scriptsSettled() {
	p.FlushCanvases()
	p.JSErrors = append(p.JSErrors[:0], p.Runtime.Errors()...)
	if p.stylesDirty {
		p.RefreshStyles()
	}
}

// beforeLive is how long scripts that are there may run before the page is shown.
// Those are often what makes it.
const beforeLive = 50 * time.Millisecond

// goLive gives the page to its owner while it loads, if that wants it.
func (p *Page) goLive() {
	if p.onLive == nil {
		return
	}
	if p.Runtime != nil && autofocuses(p.Doc) { // as the first picture is made, and not only at the end
		_, _ = p.Runtime.Call("__autofocus")
	}
	p.liveTo.Store(true) // the owner may ask as soon as it has the page
	begun := p.begun
	p.toOwner(true)
	if turn := p.onLive(p); turn != nil {
		p.turn = turn
	} else {
		if begun != nil {
			begun(false)
		}
		p.liveTo.Store(false)
	}
	p.onLive = nil
}

func (p *Page) toOwner(live bool) {
	if fn := p.begun; fn != nil {
		p.begun = nil
		fn(live)
	}
}

// Live reports whether Options.OnLive has had the page.
func (p *Page) Live() bool { return p.liveTo.Load() }

// runScripts runs the scripts of the document in their order, up to its load.
// It waits for them on this goroutine, and runs them on the one that has the
// page (take). It reports false if the page is to go before the end.
func (p *Page) runScripts(ctx context.Context, scripts []*dom.Node, staticIframes ...[]*dom.Node) bool {
	type item struct {
		n    *dom.Node
		name string
	}
	var early, late []item
	count := 0
	add := func(stops []*dom.Node) {
		for _, s := range stops {
			if s.Tag != "script" { // a style sheet
				early = append(early, item{n: s})
				continue
			}
			p.parserScripts[s] = true
			it := item{s, fmt.Sprintf("script#%d", count)}
			count++
			if afterParsing(s) {
				late = append(late, it)
			} else {
				early = append(early, it)
			}
		}
	}
	if !p.take(func() {
		p.parserScripts = map[*dom.Node]bool{}
		add(scripts)
	}) {
		return false
	}
	var frames []*dom.Node
	if len(staticIframes) > 0 {
		frames = staticIframes[0]
	}
	var load context.Context // stopping the load is the end of the document too
	var links []*dom.Node
	if !p.take(func() {
		load = p.loading()
		_, _ = p.Runtime.Call("__setReadyState", "loading", p.noJS)
		if p.atHead != nil {
			p.startLinks(p.atHead)
		}
		links = p.startLinks(p.Doc)
		p.loadRules()
		p.parsing, p.newFrames = true, true
	}) {
		return false
	}
	// Links that come in later start then.
	came := func(n *dom.Node) { links = append(links, p.startLinks(n)...) }
	a := p.arriving
	if a != nil {
		a.came = func(n *dom.Node) {
			p.cameIn(n)
			links = append(links, p.startLinks(n)...)
			n.Walk(func(n *dom.Node) {
				p.newFrames = p.newFrames || n.Tag == "iframe"
				if isFrame(n) && !slices.Contains(frames, n) {
					frames = append(frames, n)
				}
			})
		}
		came = a.came
	}
	p.opensBody = func() { p.openBody(came) }
	// Scripts hear of the links that have come, and the frames start, at the end of
	// the document, or when the parser waits for more of it.
	tellLinks := func() {
		done := links
		links = nil
		for _, n := range done {
			p.linkDone(n, p.styleOK(n) && (n.Tag == "style" || p.sheets.of[n] != nil))
		}
	}
	// startFrames has those load that the parser has brought, and forgets the others at the end
	// of the document: scripts have taken them out before they went anywhere.
	startFrames := func(end bool) {
		in := frames
		frames = nil
		p.framesBegin()
		for _, n := range in {
			if !isConnected(n) {
				if !end {
					frames = append(frames, n)
				}
				continue
			}
			if f := p.frames[n]; p.bound[n] > 0 || f != nil && f.led {
				continue // a script has sent it somewhere already
			}
			if ctx.Err() == nil {
				p.handleIframeResource(n)
			}
		}
	}
	// run goes on until a script is still to come, and returns what tells of it.
	now := make(chan struct{})
	close(now)
	run := func(list *[]item) <-chan struct{} {
		begun, budget := time.Now(), tickBudget
		if p.onLive != nil {
			budget = beforeLive
		}
		for load.Err() == nil {
			if len(*list) == 0 {
				if a == nil || list != &early {
					return nil
				}
				p.lookAhead()
				stops, wait := p.nextPart()
				if wait != nil {
					tellLinks()
					startFrames(false)
					p.startImageEvents()
					return wait
				}
				if len(stops) == 0 {
					return nil
				}
				add(stops)
				continue // they may all be for later
			}
			it := (*list)[0]
			p.bring(it.n, came)
			if it.n.Tag != "script" {
				if wait := p.sheetToCome(it.n); wait != nil {
					startFrames(false)
					return wait
				}
				*list = (*list)[1:]
				continue
			}
			if it.n.HasAttr("async") && !isData(it.n) && strings.TrimSpace(it.n.Get("src")) != "" && !p.skipExternalScripts {
				*list = (*list)[1:]
				_, _ = p.Runtime.Call("__markStarted", p.JSDOM.ID(it.n))
				p.loadScript(it.n, p.scriptPrefetch[it.n], false, nil)
				continue
			}
			if wait := p.scriptToCome(load, it.n, it.name); wait != nil {
				startFrames(false) // they go on their way while the parser stands
				return wait
			}
			if p.writesHead(it.n) {
				p.lookAhead()
				add(p.holdMore())
				if p.writesHead(it.n) && len(a.queue) == 0 && !a.ended {
					return a.in.more
				}
			}
			*list = (*list)[1:]
			p.executeScriptNode(it.n, it.name)
			// What it wrote runs next.
			var written, deferred []item
			for _, n := range p.written {
				w := item{n, writtenScript}
				if list == &early && afterParsing(n) {
					deferred = append(deferred, w)
				} else {
					written = append(written, w)
				}
			}
			if len(deferred) > 0 { // before those that the parser hasn't come to
				at := slices.IndexFunc(late, func(l item) bool { return !isConnected(l.n) })
				if at < 0 {
					at = len(late)
				}
				late = slices.Insert(late, at, deferred...)
			}
			p.written = nil
			*list = append(written, *list...)
			if (p.turn != nil || p.onLive != nil || p.wallClock) && time.Since(begun) > budget {
				return now // the page may have more to do than its scripts
			}
		}
		return nil
	}
	blank := time.Now().Add(blankFor)
	all := func(list *[]item, then func()) bool {
		for {
			var wait <-chan struct{}
			if !p.take(func() {
				if wait = run(list); wait == nil {
					then()
				}
			}) {
				return false
			}
			if wait == nil {
				return true
			}
			p.await(load.Done(), wait, blank)
		}
	}
	return all(&early, func() {
		if load.Err() == nil { // else the parser has stopped where it was
			p.bring(nil, came)
			startFrames(true)
		}
		p.logLoad("parsed")
		p.markTarget()
		_, _ = p.Runtime.Call("__parsed")
	}) && all(&late, func() {
		p.parsing = false
		if a != nil {
			p.arrived()
			p.scriptPrefetch = nil
		}
		tellLinks()
		p.framesBegin() // the empty ones are there before that
		p.logLoad("DOMContentLoaded")
		p.tellSizes()
		p.tellArrival(p.arrival) // all of it is there
		_, _ = p.Runtime.Call("__domReady")
		p.passwordNotes()
		p.formsCome()
		startFrames(true)

		p.holdLoad(-1)
		p.startImageEvents()
	})
}

// scriptToCome returns what closes when the script n of the document can run:
// it is downloaded, with what it imports. nil: it can run now.
func (p *Page) scriptToCome(ctx context.Context, n *dom.Node, name string) <-chan struct{} {
	src := strings.TrimSpace(n.Get("src"))
	if isData(n) || src != "" && p.skipExternalScripts {
		return nil
	}
	come := func(c <-chan struct{}) bool {
		select {
		case <-c:
			return true
		default:
			return false
		}
	}
	code := ""
	if src != "" {
		sf := p.scriptPrefetch[n]
		if sf == nil {
			if p.scriptPrefetch == nil {
				p.scriptPrefetch = map[*dom.Node]*scriptFetch{}
			}
			sf = p.fetchScript(ctx, src, p.from(n))
			p.scriptPrefetch[n] = sf
		}
		if !come(sf.done) {
			return sf.done
		}
		name = p.scriptURL(src)
		if sf.err == nil && isModule(n) && !n.HasAttr("integrity") {
			sf.err = fetch.VerifySRI(p.names.integrityOf(name), sf.body)
		}
		if sf.err != nil {
			return nil
		}
		code = string(sf.body)
	} else {
		code = n.TextContent()
	}
	if !isModule(n) || src == "" && !p.mayRun(n, code) {
		return nil
	}
	w := p.scriptImports[n]
	if w == nil {
		if p.scriptImports == nil {
			p.scriptImports = map[*dom.Node]*moduleWalk{}
		}
		w = p.fetchImports(code, name, nonceOf(n), n)
		p.scriptImports[n] = w
	}
	if !come(w.done) {
		return w.done
	}
	return nil
}

func isModule(n *dom.Node) bool {
	return strings.EqualFold(strings.TrimSpace(n.Get("type")), "module")
}

// scriptURL is the address of the script that src names.
func (p *Page) scriptURL(src string) string {
	if u, err := url.Parse(src); err == nil && p.Base != nil {
		return fetch.Resolve(p.Base, u).String()
	}
	return src
}

// afterParsing reports whether a script of the document runs only once all of
// the document is there: one with defer, and a module.
func afterParsing(s *dom.Node) bool {
	if s.HasAttr("async") || isData(s) {
		return false
	}
	if isModule(s) {
		return true
	}
	return s.HasAttr("defer") && s.HasAttr("src")
}

// holdLoad counts what the load event of the window waits for: the page itself,
// its pictures, and the scripts, stylesheets, pictures and frames that scripts
// have added to it meanwhile. The event fires when nothing is left, once.
func (p *Page) holdLoad(n int) {
	if p.loaded {
		return
	}
	if p.loadHolds += n; p.loadHolds < 0 && p.picturesCame() {
		p.loaded = true
		p.loadOver.Store(true)
		p.endPictureWait()
		p.tellDownloads()
		p.logLoad("load")
		_, _ = p.Runtime.Call("__loadDone", p.halted)
		if p.onLoad != nil {
			p.onLoad()
		}
		p.passwordNotes()
		p.noticeMeta()
		p.loadEnded = true
		p.lookForIcon()
	}
}

// loadScript runs the external script n when it has come, without holding up
// anything but the load event. sf is its download, if that has begun; complete
// runs it in its turn (nil: at once).
func (p *Page) loadScript(n *dom.Node, sf *scriptFetch, dynamic bool, complete func(func())) {
	ctx, base, srcAttr := p.loading(), p.Base, strings.TrimSpace(n.Get("src"))
	rt := p.Runtime // closing the page takes it from p, while this loads
	rt.Begin()
	p.holdLoad(1)
	start := time.Now()
	from := p.from(n)
	from.dynamic = dynamic
	if dynamic && !isModule(n) && !strings.EqualFold(strings.TrimSpace(n.Get("fetchpriority")), "high") {
		from.priority = "script_deferred"
	}
	var module *moduleWalk
	if isModule(n) {
		module = p.walkModules(nonceOf(n), n)
		if !n.HasAttr("integrity") {
			from.integrity = p.names.integrityOf(p.scriptURL(srcAttr))
		}
	}
	p.spawn(func(context.Context) {
		if sf == nil {
			sf = &scriptFetch{}
			sf.get(p, ctx, srcAttr, from)
		} else {
			<-sf.done
		}
		b, err := sf.body, sf.err
		dur := time.Since(start)
		resolved := srcAttr
		if base != nil {
			if u, perr := url.Parse(srcAttr); perr == nil {
				resolved = fetch.Resolve(base, u).String()
			}
		}
		if module != nil && err == nil {
			module.root(string(b), resolved, sf.policy)
			<-module.done
			err = module.failure()
		}
		rt.Post(func() {
			defer rt.Done()
			run := func() {
				defer p.holdLoad(-1)
				if n.Spent { // what wrote it was stopped
					return
				}
				if err != nil {
					p.AddNetwork(NetworkEntry{
						Kind:       "script",
						Method:     "GET",
						URL:        resolved,
						Status:     statusOf(err),
						Request:    requestOf(err),
						DurationMS: dur.Milliseconds(),
						Error:      err.Error(),
					})
					p.noteRefused(err)
					p.Warnings = append(p.Warnings, fmt.Sprintf("script %s: %v", srcAttr, err))
					_, _ = p.Runtime.Call("__loaded", p.JSDOM.ID(n), false)
					return
				}
				p.AddNetwork(NetworkEntry{
					Kind:       "script",
					Method:     "GET",
					URL:        resolved,
					Status:     200,
					DurationMS: dur.Milliseconds(),
					Bytes:      len(b),
				})
				code := string(b)
				if module != nil {
					_, _ = p.Runtime.Call("__setCurrentScript", p.JSDOM.ID(n))
					if eerr := p.executeESModule(code, resolved, 0, 0); eerr != nil {
						p.Warnings = append(p.Warnings, fmt.Sprintf("script-err(%s): %v", srcAttr, eerr))
					}
					_, _ = p.Runtime.Call("__setCurrentScript", 0)
				} else {
					_, _ = p.Runtime.Call("__setCurrentScript", p.JSDOM.ID(n))
					p.ScriptsRun++
					p.muteErrors(resolved, from)
					p.logScript(resolved)
					after := p.stopsAt("scriptFirstStatement", "")
					eerr := p.Runtime.Eval(code, resolved)
					after()
					if eerr != nil {
						p.Warnings = append(p.Warnings, fmt.Sprintf("script-err(%s): %v", srcAttr, eerr))
					}
					_, _ = p.Runtime.Call("__setCurrentScript", 0)
				}
				_, _ = p.Runtime.Call("__loaded", p.JSDOM.ID(n), true)
			}
			if run := func() { p.pending.run(p, n, run) }; complete != nil {
				complete(run)
			} else {
				run()
			}
		})
	})
}

// loadInlineModule runs the module that the element n, which a script added, has
// in it once what it imports is there. complete is as for loadScript.
func (p *Page) loadInlineModule(n *dom.Node, name string, complete func(func())) {
	_, _ = p.Runtime.Call("__markStarted", p.JSDOM.ID(n))
	code, ok := p.scriptCode(n, false)
	if !ok || !p.inlineAllowed(n, "script-src-elem", code, name == madeByScript) {
		complete(func() {})
		return
	}
	line, col := inlineAt(n, name)
	come := p.fetchImports(code, name, nonceOf(n), n)
	rt := p.Runtime
	rt.Begin()
	p.holdLoad(1)
	p.spawn(func(context.Context) {
		<-come.done
		rt.Post(func() {
			defer rt.Done()
			complete(func() {
				defer p.holdLoad(-1)
				if err := come.failure(); err != nil {
					p.Warnings = append(p.Warnings, fmt.Sprintf("script-err(%s): %v", name, err))
					_, _ = p.Runtime.Call("__loaded", p.JSDOM.ID(n), false)
					return
				}
				if err := p.executeESModule(code, name, line, col); err != nil {
					p.Warnings = append(p.Warnings, fmt.Sprintf("script-err(%s): %v", name, err))
				}
			})
		})
	})
}

// inlineAt is where the text of the inline script n begins in the document, or 0 for one that
// a script made.
func inlineAt(n *dom.Node, name string) (line, col int) {
	if name == madeByScript || name == writtenScript {
		return 0, 0
	}
	return int(n.Line), int(n.Col)
}

// executeScriptNode runs the script s, which has come (scriptToCome).
func (p *Page) executeScriptNode(s *dom.Node, fallbackName string) {
	p.pending.run(p, s, func() { p.executeScript(s, fallbackName) })
}

func (p *Page) executeScript(s *dom.Node, fallbackName string) {
	if p.Runtime == nil || s == nil {
		return
	}
	delete(p.parserScripts, s)
	if !s.HasAttr("src") && s.TextContent() == "" {
		return // it runs once a script gives it an address or a text
	}
	p.ensureModuleLoader() // for import() in classic scripts
	if isImportMap(s) {
		p.addImportMap(s, fallbackName == madeByScript)
		return
	}
	if isRules(s) {
		p.addRules(s, fallbackName == madeByScript)
		return
	}
	_, _ = p.Runtime.Call("__markStarted", p.JSDOM.ID(s))

	if n := strings.TrimSpace(s.Get("nonce")); n != "" {
		p.scriptNonce = n
	}
	srcAttr := strings.TrimSpace(s.Get("src"))
	var code string
	name := fallbackName
	if srcAttr != "" {
		if p.skipExternalScripts {
			return
		}
		sf := p.scriptPrefetch[s]
		if sf == nil {
			return
		}
		b, err, dur := sf.body, sf.err, sf.dur
		resolved := srcAttr
		var scriptOrigin, scriptReferer string
		if p.Base != nil {
			if u, perr := url.Parse(srcAttr); perr == nil {
				abs := fetch.Resolve(p.Base, u)
				resolved = abs.String()
				scriptReferer = p.referrerFor(abs)
				sameOrig := p.sameOrigin(abs)
				from := p.from(s)
				if mode, _ := from.subresourceCORS(); mode == "cors" && !sameOrig && p.origin != "" {
					scriptOrigin = p.origin
				}
			}
		}
		if err != nil {
			p.AddNetwork(NetworkEntry{
				Kind:       "script",
				Method:     "GET",
				URL:        resolved,
				Status:     statusOf(err),
				Request:    requestOf(err),
				DurationMS: dur.Milliseconds(),
				Error:      err.Error(),
				Origin:     scriptOrigin,
				Referer:    scriptReferer,
			})
			p.noteRefused(err)
			p.Warnings = append(p.Warnings, fmt.Sprintf("script %s: %v", srcAttr, err))
			_, _ = p.Runtime.Call("__loaded", p.JSDOM.ID(s), false)
			return
		}
		p.AddNetwork(NetworkEntry{
			Kind:       "script",
			Method:     "GET",
			URL:        resolved,
			Status:     200,
			DurationMS: dur.Milliseconds(),
			Bytes:      len(b),
			Origin:     scriptOrigin,
			Referer:    scriptReferer,
		})
		code = string(b)
		name = resolved
		p.muteErrors(resolved, p.from(s))
	} else {
		var ok bool
		if code, ok = p.scriptCode(s, false); !ok {
			return
		}
		if !p.inlineAllowed(s, "script-src-elem", code, fallbackName == madeByScript) {
			return
		}
	}
	if code == "" && srcAttr == "" {
		return
	}
	if isModule(s) {
		w := p.scriptImports[s]
		delete(p.scriptImports, s)
		if w != nil && w.failure() != nil {
			p.Warnings = append(p.Warnings, fmt.Sprintf("script-err(%s): %v", name, w.failure()))
			_, _ = p.Runtime.Call("__loaded", p.JSDOM.ID(s), false)
			return
		}
		modURL := name
		line, col := 0, 0
		if srcAttr == "" {
			line, col = inlineAt(s, fallbackName)
		}
		if srcAttr != "" && p.Base != nil {
			if u, perr := url.Parse(srcAttr); perr == nil {
				modURL = fetch.Resolve(p.Base, u).String()
			}
		}
		if err := p.executeESModule(code, modURL, line, col); err != nil {
			p.Warnings = append(p.Warnings, fmt.Sprintf("script-err(%s): %v", name, err))
		}
		if srcAttr != "" {
			_, _ = p.Runtime.Call("__loaded", p.JSDOM.ID(s), true)
		}
		return
	}
	_, _ = p.Runtime.Call("__setCurrentScript", p.JSDOM.ID(s))
	p.ScriptsRun++
	p.logScript(name)
	line, col, from := 0, 0, name
	if srcAttr == "" {
		line, col = inlineAt(s, fallbackName)
		if from = ""; fallbackName != writtenScript && fallbackName != madeByScript {
			from = p.Address()
		}
	}
	after := p.stopsAt("scriptFirstStatement", "")
	err := p.Runtime.EvalAt(code, from, line, col)
	after()
	if err != nil {
		p.Warnings = append(p.Warnings, fmt.Sprintf("script-err(%s): %v", name, err))
	}
	_, _ = p.Runtime.Call("__setCurrentScript", 0)
	if srcAttr != "" {
		_, _ = p.Runtime.Call("__loaded", p.JSDOM.ID(s), true)
	}
}

// muteErrors hides from the page what goes wrong in the script at address if
// it is of another origin and was loaded without asking that for permission.
func (p *Page) muteErrors(address string, from fetchFrom) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme == "data" || u.Scheme == "blob" {
		return
	}
	same := p.sameOrigin(u)
	mode, _ := from.subresourceCORS()
	if p.Runtime.Muted == nil {
		p.Runtime.Muted = map[string]bool{}
	}
	p.Runtime.Muted[address] = !same && mode == "no-cors"
}

// ---- js.Host implementation -------------------------------------------------

func (p *Page) ensureBox() *layout.Box {
	p.lookAround()
	p.ApplyAsyncImages()
	p.sizeNow()
	if p.stylesDirty || p.Styles == nil {
		p.RefreshStyles()
	}
	w := p.viewportW
	if w <= 0 {
		w = DefaultViewport
	}
	// Same cache as LayoutBox: lay out with the focus LayoutBox last used,
	// so the cached tree is valid for both (LayoutBox checks lastFocused).
	if p.boxDirty || p.lastBox == nil || p.lastWidth != w {
		p.layoutPage(w)
	}
	return p.lastBox
}

// layoutPage lays the page out at CSS width w.
func (p *Page) layoutPage(w float64) {
	if p.svgsDirty {
		p.syncInlineSVGs()
	}
	p.sortPictures()
	p.showFrames()
	p.useScreen()
	done, _ := p.traceLayout()
	p.lastBox = layout.LayoutAfter(p.lastBox, p.Doc, p.shownStyles(), p.Replaced, p.fonts, w, p.lastFocused)
	done(nil)
	p.logWork(debuglog.Layout, 1)
	p.lastWidth = w
	p.laidOut()
	if p.roomTry < roomTries && p.fitContainers(p.lastBox) {
		p.roomTry++
		defer func() { p.roomTry-- }()
		if p.RefreshStyles(); p.boxDirty {
			p.layoutPage(w)
		}
	}
}

// laidOut does what the page needs after a layout.
func (p *Page) laidOut() {
	p.fitDevice(p.lastBox)
	p.pinAcross()
	p.refit, p.underStale = true, true
	p.scrollBoxes(p.lastBox)
	p.fitFrames()
	p.placeMenu()
	p.placePlayerMenu()
	p.placeBubble()
	p.boxDirty = false
	p.sel.stale = p.sel.stale || p.sel.marked || p.sel.anchor != p.sel.focus || p.lastFocused != nil
	p.lights.stale = p.lights.stale || p.lights.any
	p.showFirst()
	p.findSnapping()
	p.loadWebFonts()
}

// refocus lays out what looks different once focused has the focus: fields, which show
// where one types. It reports false if that takes a layout of the page.
func (p *Page) refocus(focused *dom.Node) bool {
	was := p.lastFocused
	p.lastFocused = focused
	if p.boxDirty || p.lastBox == nil {
		return false
	}
	res := css.Result{Layout: true}
	for _, n := range []*dom.Node{was, focused} {
		if n == nil || n.Tag != "input" && n.Tag != "textarea" && n.Tag != "select" || !p.inDocument(n) {
			continue
		}
		st := p.Styles[n]
		if st == nil {
			return false
		}
		if st.Display != "none" {
			res.Resized = append(res.Resized, css.Move{Node: n, Old: st, New: st})
		}
	}
	p.sel.stale = true
	return len(res.Resized) == 0 || p.layoutAround(&res, nil)
}

// layoutAround brings the layout up to date after the elements in res.Resized
// got other styles, by laying out only what is around them. It reports false
// if that isn't enough. In res.Turned it leaves those that are still to do.
func (p *Page) layoutAround(res *css.Result, around *surroundings) bool {
	if p.boxDirty || p.lastBox == nil || p.MenuOpen() || p.bubble != nil || p.darkens() {
		return false
	}
	if p.svgsDirty {
		p.syncInlineSVGs()
	}
	p.useScreen()
	at := p.lastBox.Anchor(layout.View{Top: p.scrollY, H: p.viewportH})
	done, given := p.traceLayout()
	layout.PinAcross(p.lastBox, 0)
	defer p.pinAcross()
	parts, ok := layout.Again(p.lastBox, p.Styles, p.Replaced, p.fonts, p.lastFocused, res.Resized, func(b *layout.Box) { around.add(p, b.Node) })
	p.boxes = nil
	if !ok || p.boxDirty {
		given()
		return false
	}
	done(parts)
	res.Turned = slices.DeleteFunc(res.Turned, func(mv css.Move) bool {
		return slices.ContainsFunc(parts, func(b *layout.Box) bool {
			for n := mv.Node; n != nil; n = n.Up() {
				if n == b.Node {
					return true
				}
			}
			return false
		})
	})
	p.shifted += at.Moved(p.lastBox)
	p.laidOut()
	return true
}

// TakeShift is how far down what is in the window has gone since the last
// call, in a layout that is still the same one.
func (p *Page) TakeShift() (by float64) {
	by, p.shifted = p.shifted, 0
	return by
}

func findBoxForNode(b *layout.Box, target *dom.Node) *layout.Box {
	return layout.FindBox(b, target)
}

// boxIndex is the index of the page's boxes as they are now.
func (p *Page) boxIndex() *layout.Index {
	root := p.ensureBox()
	if p.boxes == nil || p.boxesOf != root || p.boxesMoved {
		p.boxes, p.boxesOf, p.boxesMoved = p.boxes.Next(root), root, false
	}
	return p.boxes
}

// boxless reports whether n has no box though what is in it is shown.
func (p *Page) boxless(n *dom.Node) bool {
	p.ensureBox()
	st := p.Styles[n]
	return st != nil && st.Display == "contents"
}

// Rect returns the border box of n relative to the viewport: its own box,
// including atomic inline boxes on line runs (buttons, inputs), or for an
// inline element the union of its line fragments.
func (p *Page) Rect(n *dom.Node) (x, y, w, h float64, ok bool) {
	if p.boxless(n) {
		return 0, 0, 0, 0, false
	}
	x, y, w, h, ok = p.boxIndex().NodeRect(n)
	if !ok {
		return 0, 0, 0, 0, false
	}
	x, y, w, h = p.boxIndex().Turned(n, x, y, w, h)
	y += p.boxIndex().ShownAt(n, p.view())
	return x - p.scrollX, y - p.scrollY, w, h, true
}

// Rects returns the boxes n is in, as x, y, w and h of each, relative to the
// viewport: an inline element has one on each line.
func (p *Page) Rects(n *dom.Node) []float64 {
	if p.boxless(n) {
		return nil
	}
	ix := p.boxIndex()
	dx, dy := -p.scrollX, ix.ShownAt(n, p.view())-p.scrollY
	var out []float64
	for _, r := range p.piecesOf(ix, n) {
		x, y, w, h := ix.Turned(n, r[0], r[1], r[2], r[3])
		out = append(out, x+dx, y+dy, w, h)
	}
	return out
}

// FlatRect is Rect without what transforms do to the size of n.
func (p *Page) FlatRect(n *dom.Node) (x, y, w, h float64, ok bool) {
	if p.boxless(n) {
		return 0, 0, 0, 0, false
	}
	x, y, w, h, ok = p.boxIndex().NodeRect(n)
	if ok {
		x, y = x-p.scrollX, y+p.boxIndex().ShownAt(n, p.view())-p.scrollY
	}
	return x, y, w, h, ok
}

// ElementAt returns the element shown at a point of the viewport, nil if the
// point is outside it.
func (p *Page) ElementAt(x, y float64) *dom.Node {
	w, h, _, _ := p.Viewport()
	if !(x >= 0 && y >= 0 && x < w && y < h) {
		return nil
	}
	box := p.ensureBox()
	if box == nil {
		return nil
	}
	n := box.HitTest(x+p.scrollX, y+p.scrollY, p.view())
	for n != nil && n.Type != dom.TypeElement {
		if n.Parent == nil {
			n = n.ShadowHost
		} else {
			n = n.Parent
		}
	}
	if n == nil {
		return p.Doc.First("html")
	}
	// A text in a slot is of the host, which gave it.
	for n.Tag == "slot" {
		in := n.AssignedNodes()
		i := slices.IndexFunc(in, func(c *dom.Node) bool {
			return c.Tag == "slot" || c.Type == dom.TypeText && strings.TrimSpace(c.Text) != ""
		})
		if i < 0 {
			break
		}
		if n = in[i]; n.Type == dom.TypeText {
			n = n.Parent
			break
		}
	}
	return n
}

// TextRects returns where the UTF-16 units from to to of the text n are, as
// x, y, w and h of each line, relative to the viewport.
func (p *Page) TextRects(n *dom.Node, from, to int) (out []float64) {
	if n.Type != dom.TypeText || n.Parent == nil {
		return nil
	}
	if from == to {
		return p.caretRects(n, from)
	}
	ix := p.boxIndex()
	dx, dy := -p.scrollX, ix.ShownAt(n.Parent, p.view())-p.scrollY
	for _, r := range p.textRects(ix, n, from, to) {
		out = append(out, r.X+dx, r.Y+dy, r.W, r.H)
	}
	return out
}

// textRects is TextRects in the document, as if nothing had scrolled.
func (p *Page) textRects(ix *layout.Index, n *dom.Node, from, to int) []layout.TextRect {
	// Layout knows the text of an element, not of its nodes, and drops white
	// space: count the other characters.
	a, b, all := 0, 0, 0
	for _, c := range n.Parent.Children {
		if c.Type != dom.TypeText {
			continue
		}
		if c == n {
			a, b = all, all
		}
		at := 0
		for _, r := range c.Text {
			if !layout.Unseen(r) {
				if c == n && at < from {
					a++
				}
				if c == n && at < to {
					b++
				}
				all++
			}
			at += max(utf16.RuneLen(r), 1)
		}
	}
	if a == b && from != to {
		return nil // only white space
	}
	return ix.TextRects(n.Parent, a, b, all)
}

// BarRoom is the room that the scroll bars of n take on each side.
func (p *Page) BarRoom(n *dom.Node) (room [4]float64) {
	if b := p.boxIndex().Box(n); b != nil {
		room = b.Bar
	}
	return room
}

// WindowBars is the room that scroll bars take of the window.
func (p *Page) WindowBars() (w, h float64) {
	p.boxIndex()
	if p.lastBox != nil {
		w, h = p.lastBox.WindowBars[0], p.lastBox.WindowBars[1]
	}
	return w, h
}

// ScrollSize is the size of what is in n, shown or not.
func (p *Page) ScrollSize(n *dom.Node) (w, h float64, ok bool) { return p.boxIndex().ScrollSize(n) }

// view is what is in the window.
func (p *Page) view() layout.View {
	_, h, _, _ := p.Viewport()
	return layout.View{Top: p.scrollY, H: h, Part: p.svgPart}
}

// settleStyles brings the styles up to date for a script that asks for one of
// what is in n, or any if n is nil, which takes a layout if they depend on it.
func (p *Page) settleStyles(n *dom.Node) {
	p.lookAround()
	if p.stylesDirty || p.Styles == nil {
		p.RefreshStyles()
	}
	if p.styler != nil && (p.boxDirty || p.lastBox == nil) && (n == nil && len(p.styler.Containers()) > 0 || p.styler.InContainer(n)) {
		p.ensureBox()
	}
}

// ComputedPart is ComputedStyle for the pseudo-element ::before or ::after of
// n.
func (p *Page) ComputedPart(n *dom.Node, pseudo, prop string) string {
	p.settleStyles(n)
	var st *css.Style
	if p.styler != nil {
		st = p.styler.PartStyle(n, pseudo)
	}
	if st == nil && strings.HasPrefix(pseudo, "::highlight") {
		return ""
	}
	if st == nil {
		st = css.Initial()
	}
	pseudo = strings.TrimLeft(pseudo, ":")
	if (pseudo == "before" || pseudo == "after") && !st.HasContent && prop == "content" {
		return "none"
	}
	var used *css.Used
	if pn := p.boxIndex().Pseudo(n, "::"+pseudo); pn != nil {
		b := p.boxIndex().Box(pn)
		used = &css.Used{W: b.W, H: b.H, Pad: b.Pad, Border: b.BorderW, Margin: b.Margin}
	}
	say := func(one string) string { return p.wholeURLs(p.styler.Computed(n, pseudo, st, one, used)) }
	prop = strings.ToLower(prop)
	prop = css.Unaliased(prop)
	if v, ok := css.ComputedShorthand(prop, say); ok {
		return v
	}
	return say(prop)
}

// standsAlone reports whether n is a block whatever its display says.
func (p *Page) standsAlone(n *dom.Node, st *css.Style) bool {
	if st.Float == "left" || st.Float == "right" || st.Position == "absolute" || st.Position == "fixed" {
		return true
	}
	return p.isItem(n)
}

// Viewport returns the viewport size and scroll offset.
func (p *Page) Viewport() (w, h, scrollX, scrollY float64) {
	p.lookAround()
	p.sizeNow()
	w, h = p.viewportW, p.viewportH
	if p.onDevice() {
		// VisualViewport's MainFrameSize: gfx::ScaleToCeiledSize, in floats.
		by := 1 / float32(p.emu.fit.least)
		w, h = math.Ceil(float64(float32(p.emu.fit.w)*by)), math.Ceil(float64(float32(p.emu.fit.h)*by))
	}
	if w <= 0 {
		w = DefaultViewport
	}
	if h <= 0 {
		h = 600
	}
	return w, h, p.scrollX, p.scrollY
}

// ScrollTo updates the page scroll offset.
func (p *Page) ScrollTo(x, y float64) {
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	p.scrollX, p.scrollY = x, y
	p.pinAcross()
}

// Changed marks style and layout stale after a DOM mutation.
func (p *Page) Changed() {
	if p.trace.On() != nil {
		p.traceStale("ScheduleStyleRecalculation", nil)
		p.traceStale("InvalidateLayout", nil)
	}
	p.noteDirty("changed")
	p.svgsDirty = p.svgsDirty || len(p.svgCache) > 0 // a shape can change without a style
	p.sheets.checked = false
	p.stylesDirty = true
	p.boxDirty = true
	p.frameDirty = true
}

// AttrChanged is Changed for an attribute of n.
func (p *Page) AttrChanged(n *dom.Node) { p.changedAt(n) }

// changedAt is Changed for n, or for kids of it. The stylesheets are looked at
// again only if one can be among these, or n in one.
func (p *Page) changedAt(n *dom.Node, kids ...*dom.Node) {
	checked := p.sheets.checked
	p.Changed()
	p.sheets.checked = checked && !inSheet(n) && !holdSheet(kids)
}

// NodeRemoved is told when a node is taken out of its place: what the mouse is
// over may be gone.
func (p *Page) NodeRemoved() { p.overLast() }

// TextChanged is Changed for an element or shadow root n in which only text is
// another.
func (p *Page) TextChanged(n *dom.Node) {
	if n.Type == dom.TypeFragment && n.ShadowHost != nil {
		n = n.ShadowHost
	}
	for up := n; up != nil; up = up.Up() {
		if up.Type == dom.TypeElement && readsText(up) {
			p.changedAt(n)
			return
		}
	}
	if p.trace.On() != nil {
		p.traceStale("InvalidateLayout", n)
	}
	p.stylesDirty = true
	switch {
	case p.boxDirty || slices.Contains(p.retexted, n):
	case len(p.retexted) == most:
		p.changedAt(n)
	default:
		p.retexted = append(p.retexted, n)
	}
}

// KidsChanged is Changed for an element or shadow root n into which kids have come, or
// which they are about to leave.
func (p *Page) KidsChanged(n *dom.Node, kids []*dom.Node) {
	if n.Type == dom.TypeFragment && n.ShadowHost != nil {
		n = n.ShadowHost
	}
	if p.boxDirty || p.lastBox == nil || n.Type != dom.TypeElement || !p.plainKids(n, kids) {
		p.changedAt(n, kids...)
		return
	}
	p.sheets.checked = p.sheets.checked && !holdSheet(kids)
	known := false
	for up := n; up != nil; up = up.Up() {
		if up.Type == dom.TypeElement && readsText(up) {
			p.changedAt(n, kids...)
			return
		}
		known = known || slices.Contains(p.rekidded, up)
	}
	// What is new in one of these is laid out with it.
	if !known || p.Styles[n] != nil && !slices.Contains(p.rekidded, n) {
		if len(p.rekidded) == most {
			p.changedAt(n, kids...)
			return
		}
		p.rekidded = append(p.rekidded, n)
	}
	if p.trace.On() != nil {
		p.traceStale("InvalidateLayout", n)
	}
	p.stylesDirty = true
}

// plainKids reports whether kids of n are few and only matter to the layout by their boxes.
func (p *Page) plainKids(n *dom.Node, kids []*dom.Node) bool {
	left := 500
	var plain func(k *dom.Node, list bool) bool
	plain = func(k *dom.Node, list bool) bool {
		if left--; left < 0 {
			return false
		}
		if k.Type == dom.TypeElement {
			if k.NS != "" || p.Styles[k].Counts() {
				return false // it is drawn by itself, or others go by its number
			}
			switch k.Tag {
			case "img", "picture", "source", "iframe", "frame", "object", "embed", "video", "audio", "canvas", "base", "link", "meta", "title", "body", "option", "optgroup":
				return false
			case "ol", "ul", "menu":
				list = true
			case "li":
				if !list {
					return false // it counts in one further out
				}
			}
		}
		for _, c := range k.Children {
			if !plain(c, list) {
				return false
			}
		}
		return k.ShadowRoot == nil || plain(k.ShadowRoot, false)
	}
	list := n.Tag == "ol" || n.Tag == "ul" || n.Tag == "menu"
	for _, k := range kids {
		if !plain(k, list) {
			return false
		}
	}
	return true
}

// readsText reports whether the text in n is for more than to be laid out.
func readsText(n *dom.Node) bool {
	if n.NS != "" || strings.EqualFold(n.Get("dir"), "auto") {
		return true
	}
	switch n.Tag {
	case "style", "script", "title", "textarea", "select", "option", "datalist", "bdi", "iframe", "object", "noscript", "template":
		return true
	}
	return false
}

// StyleChanged marks only styles stale (e.g. class/id/style attribute change);
// RefreshStyles will skip relayout if only paint-only properties changed.
func (p *Page) StyleChanged() {
	if !p.stylesDirty {
		p.traceStale("ScheduleStyleRecalculation", nil)
	}
	p.stylesDirty = true
}

// StyleChangedNode marks a single element's subtree for incremental style recalc.
func (p *Page) StyleChangedNode(n *dom.Node) {
	if !p.stylesDirty {
		p.traceStale("ScheduleStyleRecalculation", n)
	}
	p.stylesDirty = true
	p.frameDirty = true
}

// ---- __host bridge ----------------------------------------------------------

func (p *Page) hostCall(a []any) (any, error) {
	if len(a) == 0 {
		return nil, nil
	}
	op := fmt.Sprint(a[0])
	switch op {
	case "url":
		return p.URL, nil
	case "pixelRatio":
		return p.PixelRatio(), nil
	case "screen":
		return p.displayForScripts(), nil
	case "matchMedia":
		if len(a) > 1 {
			p.lookAround()
			p.sizeNow()
			p.findDisplay()
			return p.screen().Matches(fmt.Sprint(a[1])), nil
		}
		return false, nil
	case "userAgent":
		if p.fetcher != nil { // what a device says instead comes with "device"
			if ua := p.fetcher.GetUserAgent(); ua != "" {
				return ua, nil
			}
		}
		return fetch.ResolveUserAgent("chrome"), nil
	case "device":
		return p.deviceForScripts(), nil
	case "pageScale":
		if p.onDevice() {
			s := float32(p.emu.fit.scale)
			return []any{float64(s), float64(float32(p.emu.fit.w) / s), float64(float32(p.emu.fit.h) / s), p.spot.x, p.spot.y}, nil
		}
		return nil, nil
	case "panBy":
		if len(a) > 2 {
			p.PanWindow(toFloatAny(a[1]), toFloatAny(a[2]))
		}
		return nil, nil
	case "mode":
		return p.modeForScripts(), nil
	case "network":
		return p.networkForScripts(), nil
	case "webdriver":
		return p.driven() || p.fetcher != nil && p.fetcher.Automated != nil && p.fetcher.Automated(p.opened), nil
	case "baseAllowed":
		if len(a) > 1 {
			u, err := url.Parse(fmt.Sprint(a[1]))
			if err != nil {
				return false, nil
			}
			blocked, _ := p.csp.Allow(fetch.CSPUse{Directive: "base-uri", URL: u}) // readBase has told of it
			return blocked == nil, nil
		}
		return true, nil
	case "charset":
		return cmp.Or(p.charset, "UTF-8"), nil
	case "encodeQuery":
		return encodeQuery(p.charset, fmt.Sprint(a[1])), nil
	case "baseURL":
		if p.baseFrom != nil {
			return p.baseFrom.String(), nil
		}
		return "", nil
	case "referrer":
		return p.referrer, nil
	case "opaque":
		return p.opaque, nil
	case "cookie":
		p.scriptWaitsForCookies()
		if p.opaque || p.cookiesBlocked() || p.noCookies() {
			return "", nil
		}
		if p.fetcher != nil && p.fetcher.Cookies != nil && p.Base != nil {
			p.scriptReadsCookies(p.cookieURL())
			return p.fetcher.Cookies.DocumentCookie(p.cookieURL(), p.cookiesOf(p.cookieURL())), nil
		}
		var parts []string
		for k, v := range p.cookies {
			parts = append(parts, k+"="+v)
		}
		return strings.Join(parts, "; "), nil
	case "storageUsage":
		return p.storageUsage(), nil
	case "cookies":
		at := ""
		if len(a) > 1 {
			at = fmt.Sprint(a[1])
		}
		return p.readableCookies(at), nil
	case "storeCookie":
		if len(a) > 1 {
			return p.storeCookie(fmt.Sprint(a[1])), nil
		}
		return false, nil
	case "watchCookies":
		p.watchCookies()
		return nil, nil
	case "setCookie":
		if p.opaque || p.cookiesBlocked() || p.noCookies() {
			return nil, nil
		}
		if len(a) > 1 {
			raw := fmt.Sprint(a[1])
			if p.fetcher != nil && p.fetcher.Cookies != nil && p.Base != nil {
				p.scriptSetsCookie(p.cookieURL(), raw)
				p.fetcher.Cookies.SetDocumentCookie(p.cookieURL(), p.cookiesOf(p.cookieURL()), raw)
				return nil, nil
			}
			if semi := strings.IndexByte(raw, ';'); semi >= 0 {
				raw = raw[:semi]
			}
			if k, v, ok := strings.Cut(strings.TrimSpace(raw), "="); ok {
				p.cookies[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		return nil, nil
	case "farMe", "farFrames", "farParent", "farElement", "farChild", "farSite":
		id := 0
		if len(a) > 1 {
			id = toIntAny(a[1])
		}
		return p.farWindow(op, id), nil
	case "farPost":
		if len(a) > 3 {
			p.farPost(toIntAny(a[1]), fmt.Sprint(a[2]), fmt.Sprint(a[3]))
		}
		return nil, nil
	case "nested":
		return p.iframeDepth > 1, nil
	case "ancestors": // the origins of the pages around it, from the nearest on
		l := []any{}
		for _, o := range p.ancestors {
			l = append(l, o)
		}
		return l, nil
	case "lookInFrames": // the observers in frames whose scripts these can use have their turn
		for _, f := range p.frames {
			if f.bridge != nil && f.page != nil && f.page.Runtime != nil {
				_, _ = f.page.Runtime.Call("__scheduleObserverCheck")
				_, _ = f.page.Runtime.Call("__flushObservers")
			}
		}
		return nil, nil
	case "origin":
		return p.initiator(), nil
	case "hasParent":
		return p.parentPostMessage != nil, nil
	case "parentPostMessage":
		if p.parentPostMessage != nil && len(a) > 1 {
			targetOrigin := "*"
			if len(a) > 2 && a[2] != nil {
				targetOrigin = fmt.Sprint(a[2])
			}
			p.parentPostMessage(fmt.Sprint(a[1]), targetOrigin, p.Runtime.V8().Lead("postMessage"))
			p.logMessage("to the page around it", fmt.Sprint(a[1]), p.origin, targetOrigin, "")
		}
		return nil, nil
	case "idb":
		return p.idbHost(a[1:]), nil
	case "buckets":
		return p.bucketHost(a[1:]), nil
	case "inBucket":
		return p.scriptInBucket(a[1:])
	case "storageList":
		b, _ := json.Marshal(p.LocalStorageSnapshot())
		return string(b), nil
	case "storageGet":
		if len(a) > 1 {
			k := fmt.Sprint(a[1])
			if p.store != nil && p.storageKey() != "" {
				if v, ok, err := p.store.WebStorageGet(p.ctxOrBG(), p.storageKey(), k); err == nil && ok {
					return v, nil
				}
				return nil, nil
			}
			if v, ok := p.localStorage[k]; ok {
				return v, nil
			}
		}
		return nil, nil
	case "storageSet":
		if len(a) > 2 {
			k, v := fmt.Sprint(a[1]), fmt.Sprint(a[2])
			was := p.wasStored(true, k)
			defer func() { p.changedStorage(true, &k, was, &v) }()
			p.localStorage[k] = v
			p.logStorage("local", "set", k, v)
			if p.store != nil && p.storageKey() != "" {
				_ = p.store.WebStorageSet(p.ctxOrBG(), p.storageKey(), k, v)
				return nil, nil
			}
		}
		return nil, nil
	case "storageDel":
		if len(a) > 1 {
			k := fmt.Sprint(a[1])
			was := p.wasStored(true, k)
			defer func() { p.changedStorage(true, &k, was, nil) }()
			delete(p.localStorage, k)
			p.logStorage("local", "remove", k, "")
			if p.store != nil && p.storageKey() != "" {
				_ = p.store.WebStorageDelete(p.ctxOrBG(), p.storageKey(), k)
				return nil, nil
			}
		}
		return nil, nil
	case "storageClear":
		p.logStorage("local", "clear", "", "")
		p.clearedStorage(true)
		p.localStorage = map[string]string{}
		if p.store != nil && p.storageKey() != "" {
			_ = p.store.WebStorageClear(p.ctxOrBG(), p.storageKey())
			return nil, nil
		}
		return nil, nil
	case "sessionList":
		b, _ := json.Marshal(p.SessionStorageSnapshot())
		return string(b), nil
	case "sessionGet":
		if len(a) > 1 {
			k := fmt.Sprint(a[1])
			sessionMu.Lock()
			defer sessionMu.Unlock()
			if v, ok := p.sessionBucket()[k]; ok {
				return v, nil
			}
		}
		return nil, nil
	case "sessionSet":
		if len(a) > 2 {
			k, v := fmt.Sprint(a[1]), fmt.Sprint(a[2])
			was := p.wasStored(false, k)
			sessionMu.Lock()
			p.sessionBucket()[k] = v
			sessionMu.Unlock()
			p.changedStorage(false, &k, was, &v)
			p.logStorage("session", "set", fmt.Sprint(a[1]), fmt.Sprint(a[2]))
		}
		return nil, nil
	case "sessionDel":
		if len(a) > 1 {
			k := fmt.Sprint(a[1])
			was := p.wasStored(false, k)
			sessionMu.Lock()
			delete(p.sessionBucket(), k)
			sessionMu.Unlock()
			p.changedStorage(false, &k, was, nil)
			p.logStorage("session", "remove", fmt.Sprint(a[1]), "")
		}
		return nil, nil
	case "sessionClear":
		p.logStorage("session", "clear", "", "")
		p.clearedStorage(false)
		if p.sessionStorage != nil {
			sessionMu.Lock()
			p.sessionStorage[p.sessionOriginKey()] = map[string]string{}
			sessionMu.Unlock()
		}
		return nil, nil
	case "clipboardWrite": // text, and whether it is of execCommand
		return len(a) > 1 && p.copyOut(fmt.Sprint(a[1]), len(a) > 2), nil
	case "bcPost":
		if p.broadcast != nil && p.storageKey() != "" && len(a) >= 3 {
			p.broadcast.Post(p, cmp.Or(p.origin, "null"), fmt.Sprint(a[1]), fmt.Sprint(a[2]))
		}
		return nil, nil
	case "frameFocus":
		if len(a) > 2 {
			if f := p.frames[p.JSDOM.Node(toIntAny(a[1]))]; f != nil && f.page != nil {
				p.Runtime.Post(func() { f.windowFocus(a[2] == true) })
			}
		}
		return nil, nil
	case "fullscreen":
		if len(a) > 1 && a[1] == "auto" {
			return p.automaticFullscreenAllowed(), nil
		}
		if len(a) > 1 && a[1] == "size" {
			return int(p.fullSize), nil
		}
		if len(a) > 1 && a[1] == "told" {
			for _, f := range p.frames {
				if p.fullSize != sizeUnknown {
					f.page.FullSized(p.fullSize == sizeSettled)
				}
			}
			return nil, nil
		}
		if len(a) > 2 && a[1] == "leave" {
			if f := p.frames[p.JSDOM.Node(toIntAny(a[2]))]; f != nil && f.page != nil {
				sub := f.page
				p.Runtime.Post(sub.ExitFullscreen)
			}
			return nil, nil
		}
		if len(a) > 1 && a[1] != "can" {
			p.fullSize = min(p.fullSize, sizeMoving)
			p.full = p.canFull && a[1] == "on"
			if p.fullUp != nil {
				if p.fullUp(p.full) {
					p.fullSize = sizeMoving
				}
			} else {
				p.onFull()
			}
		}
		return p.canFull, nil
	case "windowClose":
		if len(a) < 2 {
			p.closeWindow()
			return nil, nil
		}
		return p.windowHost(op, a[1:]), nil
	case "windowOpen", "windowOpener", "windowName", "windowClosed", "windowAt", "windowPost", "windowGo", "windowLead", "windowShow", "windowWrite", "windowActive":
		return p.windowHost(op, a[1:]), nil
	case "soundRate": // of the device that a page's sound goes to
		return speakers.DeviceRate(), nil
	case "inlineAllowed": // an event attribute, or a javascript: address
		return len(a) > 2 && p.textAllowed(fmt.Sprint(a[1]), fmt.Sprint(a[2])), nil
	case "timerText": // the text that a timer is to run
		return p.evalMay(false), nil
	case "codegen": // the browser's own scripts make a function of a string
		if len(a) > 1 {
			p.Runtime.AllowEval(toBoolAny(a[1]) || p.evalAllowed)
		}
		return p.evalAllowed, nil
	case "follow":
		if len(a) > 2 && p.JSDOM != nil {
			if n := p.JSDOM.Node(toIntAny(a[1])); n != nil {
				return p.elsewhere(n, "", fmt.Sprint(a[2]), nil), nil
			}
		}
		return false, nil
	case "fontAxes": // of the text on a canvas
		if len(a) < 2 || p.fonts == nil || len(p.webFonts) == 0 {
			return "", nil
		}
		p.settleStyles(nil)
		st := p.Styles[p.JSDOM.Node(toIntAny(a[1]))]
		if st == nil {
			return "", nil
		}
		if st.FontAxes.Plain {
			return st.FontAxes.Settings + "\x1eplain", nil
		}
		return st.FontAxes.Settings, nil
	case "loading":
		if len(a) > 1 {
			if n := p.JSDOM.Node(toIntAny(a[1])); n != nil {
				p.lazyChanged(n)
			}
		}
		return nil, nil
	case "imageSrc":
		if len(a) > 1 {
			if n := p.JSDOM.Node(toIntAny(a[1])); n != nil {
				if l, ok := p.lazy.of.find(n); ok && !l.started {
					return "", nil
				}
				return p.imageSrc(n), nil
			}
		}
		return "", nil
	case "pictureNow":
		n := p.JSDOM.Node(toIntAny(a[1]))
		if n == nil {
			return nil, nil
		}
		p.pictureAsked(n)
		there := p.pictureNow(n)
		if there {
			delete(p.pictures, weak.Make(n))
		}
		if p.imageSrc(n) == "" {
			return "", nil
		}
		return there, nil
	case "pictureGone":
		if n := p.JSDOM.Node(toIntAny(a[1])); n != nil {
			p.clearPicture(n)
		}
		return nil, nil
	case "imageGood":
		return len(a) > 1 && p.picture(p.JSDOM.Node(toIntAny(a[1]))) != nil, nil
	case "imageSize":
		if len(a) > 1 {
			n := p.JSDOM.Node(toIntAny(a[1]))
			if n != nil && p.isChanging(n) {
				return nil, nil
			}
			if img := p.picture(n); img != nil {
				d := float64(n.Density)
				if len(a) > 2 { // of the file
					d = 1
				}
				w, h := skia.NaturalOf(img, d).Size()
				if _, ok := img.(*skia.SVG); ok {
					return []any{int(math.Round(w)), int(math.Round(h))}, nil
				}
				return []any{int(float32(w)), int(float32(h))}, nil
			}
			if src, ok := p.broken[weak.Make(n)]; ok && src == p.imageSrc(n) {
				return []any{0, 0}, nil
			}
		}
		return nil, nil
	case "mayStart": // whether the script element is not for the parser to run
		return len(a) > 1 && !p.parserScripts[p.JSDOM.Node(toIntAny(a[1]))], nil
	case "script":
		if len(a) > 1 {
			n := p.JSDOM.Node(toIntAny(a[1]))
			if !isExecutableScript(n) {
				return false, nil // it may be one later
			}
			if isExecutableScript(n) && !n.Spent && !p.noJS {
				if len(a) > 4 {
					if text, ok := a[4].(string); ok {
						if p.trustedCode == nil {
							p.trustedCode = map[*dom.Node]string{}
						}
						p.trustedCode[n] = text
					}
				}
				srcAttr := strings.TrimSpace(n.Get("src"))
				written := len(a) > 3 && toBoolAny(a[3])
				p.pending.note(p, n, "PendingScript")
				if isData(n) && !written {
					p.executeScriptNode(n, "")
				} else if written && p.parsing && (srcAttr != "" || len(p.written) > 0) {
					p.written = append(p.written, n)
				} else if srcAttr == "" && isModule(n) {
					complete := func(run func()) { run() }
					if written {
						complete = p.Runtime.ReserveInOrder()
					}
					p.loadInlineModule(n, madeByScript, complete)
				} else if written && srcAttr == "" {
					p.Runtime.ReserveInOrder()(func() { p.executeScriptNode(n, writtenScript) })
				} else if srcAttr == "" {
					p.executeScriptNode(n, madeByScript)
				} else if !p.skipExternalScripts {
					_, _ = p.Runtime.Call("__markStarted", p.JSDOM.ID(n))
					// A script whose .async was set to false runs in insertion
					// order, however its download races the others (HTML's
					// in-order list). Boq/Wiz module loaders (accounts.google.com)
					// rely on it: each module calls functions an earlier one defines.
					var complete func(func())
					if written || len(a) > 2 && toBoolAny(a[2]) {
						complete = p.Runtime.ReserveInOrder()
					}
					p.loadScript(n, nil, !written, complete)
				}
			}
		}
		return nil, nil
	case "openBody": // for document.write in the head
		if p.opensBody != nil {
			p.opensBody()
		}
		return nil, nil
	case "opened": // document.open: an empty frame has the address of the page that opened it from now on
		p.byScript = true
		p.restarts()
		if at, _, _ := strings.Cut(p.URL, "#"); at == aboutBlank && p.holder != nil && !p.atAddress {
			to, _, _ := strings.Cut(p.holder.URL, "#")
			p.URL = to
			p.tellOpened()
			return to, nil
		}
		p.tellOpened()
		return nil, nil
	case "frameLoad": // the window of a frame has had its load event → whether the frame gets its own now
		if p.holder != nil {
			if f := p.holder.frames[p.heldIn]; f != nil && (f.page == p || f.page == nil) && f.bridge != nil && f.load != nil {
				if f.page == nil { // what hears of it may use the page at once
					p.liveTo.Store(true)
					p.onLive = nil
					p.holder.showFrame(p.heldIn, f, p)
				}
				p.holder.telling = true // the window has its pageshow before the page around it goes on
				f.tellLoad()
				p.holder.telling = false
				return true, nil
			}
		}
		return false, nil
	case "writtenStep": // what a document that a script has written has come to
		if len(a) > 1 {
			p.traceLoad(fmt.Sprint(a[1]))
		}
		return nil, nil
	case "written": // the end of what document.write has written → whether no script is to come
		if p.Runtime.InOrderPending() == 0 {
			return true, nil
		}
		p.Runtime.ReserveInOrder()(func() { p.Runtime.Post(func() { _, _ = p.Runtime.Call("__writtenDone") }) })
		return nil, nil
	case "bubble":
		if len(a) > 3 {
			p.showBubble(p.JSDOM.Node(toIntAny(a[1])), fmt.Sprint(a[2]), fmt.Sprint(a[3]))
		}
		return nil, nil
	case "chooseFiles":
		if len(a) > 1 {
			if n := p.JSDOM.Node(toIntAny(a[1])); n != nil {
				p.chooseFiles(n)
			}
		}
		return nil, nil
	case "touch":
		if len(a) > 1 {
			if f := p.JSDOM.Node(toIntAny(a[1])); f != nil {
				p.touch(forms.Controls(f))
			}
		}
		return nil, nil
	case "focus":
		if len(a) > 1 {
			if len(a) > 2 && a[2] == true {
				p.userFocus()
			} else {
				p.ring.shown, p.ring.said = false, false
				if len(a) > 3 {
					p.ring.shown, p.ring.said = a[3].(bool)
				}
			}
			n := p.JSDOM.Node(toIntAny(a[1]))
			p.setFocusState(n)
			return n != nil && p.onFocus == nil && p.tookFocus(), nil
		}
		return nil, nil
	case "resource":
		if len(a) > 1 {
			n := p.JSDOM.Node(toIntAny(a[1]))
			if n != nil {
				switch n.Tag {
				case "style":
					p.changeStyle(n, p.styleText(n))
				case "link":
					if isConnected(n) {
						p.loadManifest(n)
						p.loadLink(n)
					}
				case "img", "input":
					if n.IsPicture() {
						p.loadScriptImage(n, len(a) > 2)
						if len(a) == 2 {
							delete(p.pictures, weak.Make(n))
						}
					}
				case "image":
					if isSVGPicture(n) {
						p.loadScriptImage(n, len(a) > 2)
						if len(a) == 2 {
							delete(p.pictures, weak.Make(n))
						}
					}
				case "meta":
					p.addPolicy(n)
				case "base":
					if p.baseFrom != nil {
						p.readBase(p.baseFrom)
					}
				case "iframe":
					if r := p.framed[n]; r != nil && r.begun && len(a) > 2 {
						p.frameLeft(n, r) // it is in another place now, with a new frame
					}
					if at := blankOf(n); at != "" && n.Get("srcdoc") == "" {
						f := p.frames[n]
						if strings.HasPrefix(at, aboutBlank+"#") && (f == nil || f.page != nil && f.page.URL == aboutBlank) {
							if f != nil {
								f.page.moveTo(at)
							}
							return nil, nil // a place in the page that is there already
						}
						p.leaveBlank(n)
						return true, nil // the empty page is there at once
					}
					p.handleIframeResource(n)
				}
			}
		}
		return nil, nil
	case "sheet":
		return p.handleSheet(a[1:]), nil
	case "leads": // the empty page that a frame begins with
		if p.holder != nil {
			p.holder.dontSend(nil, p.heldIn)
			if f := p.holder.frames[p.heldIn]; f != nil {
				f.led = true
			}
			p.holder.notLazy(p.heldIn)
		}
		return nil, nil
	case "frameState", "frameBlank", "frameEmpty":
		if n := p.JSDOM.Node(toIntAny(a[1])); n != nil {
			switch op {
			case "frameBlank":
				return p.blankFrame(n), nil
			case "frameEmpty":
				return p.waitingFrame(n), nil
			}
			return p.frameState(n), nil
		}
		return nil, nil
	case "framePost":
		if len(a) > 3 {
			return p.postToFrame(p.JSDOM.Node(toIntAny(a[1])), fmt.Sprint(a[2]), fmt.Sprint(a[3])), nil
		}
		return false, nil
	case "canvas":
		return p.handleCanvasOp(a[1:]), nil
	case "canvasBatch":
		if len(a) >= 3 {
			if raw, ok := a[2].(string); ok {
				p.handleCanvasBatch(toIntAny(a[1]), raw)
			}
		}
		return nil, nil
	case "canvasSync":
		if len(a) >= 3 && p.JSDOM != nil && p.Runtime != nil {
			n := p.JSDOM.Node(toIntAny(a[1]))
			if img := p.Runtime.CanvasImage(toIntAny(a[2])); n != nil && img != nil {
				was := p.picture(n)
				p.setPicture(n, img)
				if p.inDocument(n) {
					switch {
					case p.boxDirty || p.lastBox == nil:
						p.noteDirty("canvas:box")
						p.boxDirty = true
						p.frameDirty = true
					case was != nil && was.Bounds() == img.Bounds() && (was == img || layout.Repicture(p.lastBox, was, img)):
						if !p.redrawn(n) {
							if !p.motions.shown || p.stylesDirty {
								p.noteDirty("canvas:redrawn")
								p.frameDirty = true
							} else {
								ix := p.oldIndex()
								if _, _, _, _, ok := ix.NodeRect(n); ix.Box(n) != nil || ok {
									p.noteDirty("canvas:redrawn")
									p.frameDirty = true
								}
							}
						}
					default:
						if st := p.Styles[n]; p.stylesDirty || st == nil || st.Display != "none" {
							p.noteDirty("canvas:new")
							p.boxDirty = true
							p.frameDirty = true
						}
					}
				}
				if p.canvasIDs == nil {
					p.canvasIDs = map[weak.Pointer[dom.Node]]int{}
				}
				if _, ok := p.canvasIDs[weak.Make(n)]; !ok {
					maps.DeleteFunc(p.canvasIDs, func(at weak.Pointer[dom.Node], _ int) bool { return at.Value() == nil })
				}
				p.canvasIDs[weak.Make(n)] = toIntAny(a[2])
				p.drewCanvas(n, img)
			}
		}
		return nil, nil
	case "integrity": // of what fetch has brought
		if len(a) < 4 {
			return false, nil
		}
		b, err := base64.StdEncoding.DecodeString(fmt.Sprint(a[2]))
		if err == nil {
			err = fetch.VerifySRI(fmt.Sprint(a[1]), b)
		}
		if err != nil {
			sum := sha256.Sum256(b)
			p.AddNote(FromSecurity, "error", "Failed to find a valid digest in the 'integrity' attribute for resource '"+fmt.Sprint(a[3])+"' with computed SHA-256 integrity '"+base64.StdEncoding.EncodeToString(sum[:])+"'. The resource has been blocked.")
		}
		return err == nil, nil
	case "hears": // whether the developer tools want to know of a request that nobody sends
		return p.fetcher != nil && fetch.Watching(p.ctxOrBG()), nil
	case "fetchedHere":
		return nil, p.tellHere(a)
	case "fetch", "fetchNow":
		if len(a) < 5 {
			return false, nil
		}
		id := toIntAny(a[1])
		method := strings.ToUpper(strings.TrimSpace(fmt.Sprint(a[2])))
		if method == "" {
			method = http.MethodGet
		}
		reqURL := fmt.Sprint(a[3])
		hdrJSON := fmt.Sprint(a[4])
		var bodyBytes []byte
		if len(a) > 5 && a[5] != nil {
			if s := fmt.Sprint(a[5]); s != "" {
				if len(a) > 6 && a[6] == true {
					if dec, derr := base64.StdEncoding.DecodeString(s); derr == nil {
						bodyBytes = dec
					} else {
						bodyBytes = []byte(s)
					}
				} else {
					bodyBytes = []byte(s)
				}
			}
		}
		u, err := url.Parse(reqURL)
		if err != nil {
			p.Runtime.Post(func() {
				_, _ = p.Runtime.Call("__fetchDone", id, false, 0, "", "", err.Error())
			})
			return true, nil
		}
		if p.Base != nil {
			u = fetch.Resolve(p.Base, u)
		}
		if p.breaks.Request != nil {
			p.breaks.Request(u.String())
		}
		if u.Scheme == "file" { // as in Chromium, not even from a file
			p.Runtime.Post(func() {
				_, _ = p.Runtime.Call("__fetchDone", id, false, 0, "", "", "scripts can't fetch file URLs")
			})
			return true, nil
		}
		csp := p.csp
		if csp.Upgrades() {
			u = fetch.Upgraded(u)
		}
		at := p.askedAt(nil)
		if err := p.connectAllowed(csp, u, nil, at); err != nil {
			tell := p.sayViolations()
			if len(a) < 15 || a[14] != "xmlhttprequest" && a[14] != "beacon" {
				p.AddConsole("error", "Fetch API cannot load "+u.String()+". Refused to connect because it violates the document's Content Security Policy.")
			}
			p.Runtime.Post(func() {
				tell()
				_, _ = p.Runtime.Call("__fetchDone", id, false, 0, "", "", "Failed to fetch")
			})
			return true, nil
		}
		if p.fetcher == nil {
			return false, nil
		}
		reqHeader := make(http.Header)
		if hdrJSON != "" && hdrJSON != "{}" {
			var parsed map[string]string
			if err := json.Unmarshal([]byte(hdrJSON), &parsed); err == nil {
				for k, v := range parsed {
					if !fetch.ForbiddenHeader(k, v) {
						reqHeader.Set(k, v)
					}
				}
			}
		}
		initiatorOrigin := p.initiator()
		if ref := p.chosenReferrer(u, a); ref != "" {
			reqHeader.Set("Referer", ref)
		}
		policy := p.chosenPolicy(a)
		if a[0] == "fetch" && u.Scheme == "blob" && !p.fetcher.HasBlob(u.String()) {
			how := "fetch"
			if len(a) > 14 && a[14] == "xmlhttprequest" {
				how = "xmlhttprequest"
			}
			err := p.tellHere([]any{"", how, method, u.String(), hdrJSON, false, 0, "", "", "", "net::ERR_FILE_NOT_FOUND"})
			p.Runtime.Post(func() {
				_, _ = p.Runtime.Call("__fetchDone", id, false, 0, "", "", "Failed to fetch")
			})
			return true, err
		}
		creds := "same-origin"
		if len(a) > 7 && a[7] != nil {
			creds = strings.ToLower(strings.TrimSpace(fmt.Sprint(a[7])))
		}
		fetchMode, passed := "cors", false
		if len(a) > 8 && a[8] != nil {
			if m := strings.ToLower(strings.TrimSpace(fmt.Sprint(a[8]))); m != "" && m != "navigate" {
				fetchMode = m
			} else if m == "navigate" && p.self != nil && p.self.sw != nil {
				fetchMode, passed = "same-origin", true
			}
		}
		redirect := "follow"
		if len(a) > 9 && a[9] != nil {
			redirect = fmt.Sprint(a[9])
		}
		priority := "" // "low" or "beacon"; "high" is what goes without saying
		if len(a) > 13 && (a[13] == "low" || a[13] == "beacon") {
			priority = a[13].(string)
		}
		cache := ""
		if len(a) > 10 && a[10] != nil {
			cache = fmt.Sprint(a[10])
		}
		if fetchMode == "no-cors" {
			for k, vs := range reqHeader {
				if k != "Referer" && !fetch.SafeHeader(k, strings.Join(vs, ", ")) {
					reqHeader.Del(k)
				}
			}
		}
		var mixed []byte
		if len(a) > 16 && a[16] == true {
			mixed = bodyBytes
		}
		by, shown := p.initiatedBy(nil), ""
		if by != nil && len(a) > 14 && a[14] == "track" { // of a <track>, for its video
			by, shown = p.startedBy(p.trackOf(u), false), "track"
		}
		issue, summary := "", "" // which the tools show with the error of a fetch() that nobody handles
		if xhr := len(a) > 14 && a[14] == "xmlhttprequest"; !xhr && a[0] != "fetchNow" {
			issue, summary = p.earlyIssue(u, fetchMode, redirect, initiatorOrigin)
		}
		if a[0] == "fetchNow" {
			return p.fetchNow(fetch.Request{
				By:     by,
				Method: method, URL: u.String(), Header: reqHeader, Body: bodyBytes, Credentials: creds, Redirect: redirect,
				InitiatorOrigin: initiatorOrigin, Mode: fetchMode, Dest: "empty", XHR: true,
			}), nil
		}
		fetchCtx, fetchCancel := context.WithCancel(p.ctxOrBG())
		keep := len(a) > 15 && a[15] == true
		if keep { // what a page sends as it is left
			fetchCancel()
			fetchCtx, fetchCancel = context.WithTimeout(context.WithoutCancel(p.ctxOrBG()), keptFor)
		}
		p.fetchMu.Lock()
		if p.fetchCancels == nil {
			p.fetchCancels = map[int]context.CancelFunc{}
		}
		p.fetchCancels[id] = fetchCancel
		p.fetchMu.Unlock()
		resolvedURL := u.String()
		reqPreview := previewText(string(bodyBytes), 16384)
		start := time.Now()
		rt := p.Runtime
		if rt == nil {
			fetchCancel()
			p.fetchMu.Lock()
			delete(p.fetchCancels, id)
			p.fetchMu.Unlock()
			return nil, nil
		}
		rt.Begin()
		steps := &steps{}
		ans := &answer{rt: rt, id: id, creds: creds == "include", keep: keep, page: p, room: make(chan struct{}, 1), facts: func(res *fetch.Response) map[string]any { return p.stepsOf(steps, p.timingOf(resolvedURL, res)) }}
		if p.answers == nil {
			p.answers = map[int]*answer{}
		}
		p.answers[id] = ans
		xhr := len(a) > 14 && a[14] == "xmlhttprequest"
		ans.promised = !xhr
		if !xhr && fetch.Watching(fetchCtx) {
			ans.reads = &fetch.Reading{}
		}
		entry := NetworkEntry{Kind: "fetch", Method: method, URL: resolvedURL, ReqBody: reqPreview}
		var failure error
		blocked := ""
		ans.done = func() {
			p.AddNetwork(entry)
			if entry.Status >= 400 {
				p.noteFailed(entry, start, nil)
			} else if failure != nil {
				p.noteFailed(entry, start, failure)
			}
			if blocked != "" {
				p.sayRefused(failure, blocked, resolvedURL, initiatorOrigin)
			}
			delete(p.answers, id)
			rt.Done()
		}
		asked, dest := "", "empty"
		if xhr {
			dest = "xmlhttprequest"
		}
		_, refused := p.securedAs(u, dest, func(err error) string {
			if asked = fetch.NewID(); err != nil {
				p.fetcher.TellRefused(p.withTop(p.ctxOrBG()), fetch.Request{ID: asked, By: by, Method: method, URL: resolvedURL, Header: reqHeader, Body: bodyBytes,
					Credentials: creds, InitiatorOrigin: initiatorOrigin, Mode: fetchMode, Dest: "empty", Shown: shown, XHR: xhr, Policy: policy, Priority: priority}, "mixed-content")
			}
			return asked
		})
		early := p.takeReadied(resolvedURL, method, fetchMode, creds, reqHeader, keep)
		var turn *fetch.Order
		if fetch.Watching(fetchCtx) {
			turn = p.lastTurn.Next()
			p.lastTurn = turn
		}
		p.spawn(func(context.Context) {
			defer turn.Over()
			defer func() {
				fetchCancel()
				p.fetchMu.Lock()
				delete(p.fetchCancels, id)
				p.fetchMu.Unlock()
			}()
			streamed := false
			do := p.do
			if early != nil {
				do = func(ctx context.Context, _ fetch.Request) (*fetch.Response, error) { return early.wait(ctx) }
			}
			if refused != nil {
				do = func(context.Context, fetch.Request) (*fetch.Response, error) { return nil, refused }
			}
			res, err := do(steps.watch(fetchCtx), fetch.Request{
				ID:              asked,
				By:              by,
				Method:          method,
				URL:             resolvedURL,
				Header:          reqHeader,
				Body:            bodyBytes,
				Mixed:           mixed,
				Credentials:     creds,
				Redirect:        redirect,
				Cache:           cache,
				InitiatorOrigin: initiatorOrigin,
				Mode:            fetchMode,
				Passed:          passed,
				Dest:            "empty",
				Shown:           shown,
				XHR:             xhr,
				Reading:         ans.reads,
				Order:           turn,
				Policy:          policy,
				Priority:        priority,
				OnHead:          func(r *fetch.Response) { streamed = true; ans.head(r) },
				OnBody:          func(b []byte) error { return ans.body(fetchCtx, b) },
				Allow:           func(to *url.URL) error { return p.connectAllowed(csp, to, u, at) },
			})
			var bad *fetch.StatusError // an answer, whatever its status, is not a failure
			failed := err != nil && (res == nil || !errors.As(err, &bad))
			if !streamed && !failed {
				ans.head(res)
				failed = ans.body(fetchCtx, res.Body) != nil
			}
			// deliver reads none of these before end.
			entry.DurationMS = time.Since(start).Milliseconds()
			entry.Bytes = ans.size
			entry.ResBody = previewText(string(ans.start), 4096)
			if err != nil {
				failure = err
				entry.Error = err.Error()
			}
			if ans.res != nil {
				entry.Status, entry.Request = ans.res.StatusCode, ans.res.Request
				if ans.res.URL != "" {
					entry.URL = ans.res.URL
				}
			}
			if errors.Is(err, fetch.ErrCORS) && early == nil { // the link has told of it
				by := "fetch"
				if xhr {
					by = "xmlhttprequest"
				}
				blocked = by
				if issue == "" {
					issue = p.corsIssue(err, resolvedURL, initiatorOrigin)
				}
			}
			request := fetch.RequestOf(err)
			if summary != "" {
				request = "" // Chromium sends none
			}
			for k, v := range map[string]string{"requestId": request, "issueId": issue, "issueSummary": summary} {
				if v == "" || !failed {
					continue
				}
				if ans.about == nil {
					ans.about = map[string]any{}
				}
				ans.about[k] = v
			}
			ans.end(failed)
		})
		return true, nil
	case "fetchRead":
		if len(a) > 2 {
			if r := p.readings[toIntAny(a[1])]; r != nil {
				delete(p.readings, toIntAny(a[1]))
				r.Over(a[2] == true)
			}
		}
		return nil, nil
	case "fetchTook":
		if len(a) > 2 {
			if ans := p.answers[toIntAny(a[1])]; ans != nil {
				ans.took(toIntAny(a[2]))
			}
		}
		return nil, nil
	case "idna":
		if s, ok := a[1].(string); ok {
			if name, err := fetch.HostName(s); err == nil && name != "" {
				return name, nil
			}
		}
		return nil, nil
	case "squeeze":
		return p.squeezeHost(a[1:]), nil
	case "fetchAbort":
		if len(a) > 1 {
			id := toIntAny(a[1])
			if ans := p.answers[id]; ans != nil && ans.reads != nil {
				ans.reads.Over(true)
			}
			p.fetchMu.Lock()
			cancel := p.fetchCancels[id]
			delete(p.fetchCancels, id)
			p.fetchMu.Unlock()
			if cancel != nil {
				cancel()
			}
		}
		return nil, nil
	case "sw":
		return p.swHost(a[1:])
	case "worker":
		return p.workerHost(a[1:])
	case "port":
		return p.portHost(a[1:])
	case "ws":
		return p.socketHost(a[1:]), nil
	case "es":
		return p.eventsHost(a[1:]), nil
	case "lock":
		return p.lockHost(a[1:]), nil
	case "speculate":
		p.rulesChange()
		p.speculate("now", nil)
		return nil, nil
	case "files":
		return p.filesHost(a[1:]), nil
	case "credential":
		return p.credentialHost(a[1:]), nil
	case "markup":
		return p.markupHost(a[1:]), nil
	case "mediaEnumerate":
		b, _ := json.Marshal(p.devices())
		return string(b), nil
	case "mediaGetUserMedia":
		if len(a) > 3 {
			p.getUserMedia(toIntAny(a[1]), toBoolAny(a[2]), toBoolAny(a[3]))
		}
		return nil, nil
	case "eyeDropper":
		if len(a) > 2 && a[2] == "open" {
			p.openDropper(toIntAny(a[1]))
		} else {
			p.shutDropper()
		}
		return nil, nil
	case "clipboardRead":
		if len(a) > 1 {
			p.readClipboard(toIntAny(a[1]))
		}
		return nil, nil
	case "notificationRequest":
		if len(a) > 1 {
			p.requestNotificationPermission(toIntAny(a[1]))
			return true, nil
		}
		return false, nil
	case "notificationShow":
		title, body := "", ""
		if len(a) > 1 {
			title = fmt.Sprint(a[1])
		}
		if len(a) > 2 {
			body = fmt.Sprint(a[2])
		}
		return p.showNotification(title, body), nil
	case "mediaTrackStop":
		if len(a) > 1 {
			p.stopTrack(fmt.Sprint(a[1]))
		}
		return nil, nil
	case "mediaTrackEnabled":
		if len(a) > 2 {
			if c := p.captures.get(fmt.Sprint(a[1])); c != nil {
				c.off.Store(!toBoolAny(a[2]))
			}
		}
		return nil, nil
	case "mediaAttach":
		if len(a) > 2 && p.JSDOM != nil {
			if n := p.JSDOM.Node(toIntAny(a[1])); n != nil {
				p.attachTrack(n, fmt.Sprint(a[2]))
			}
		}
		return nil, nil
	case "permissionLent":
		if len(a) < 2 {
			return "", nil
		}
		return p.asks.borrowed(fmt.Sprint(a[1])), nil
	case "permissionState":
		if len(a) < 2 {
			return "", nil
		}
		switch a[1] {
		case "local-network-access": // the old name of both
			return p.asks.answer(LocalNetwork), nil
		case Notifications:
			return p.sitePermissionState(Notifications, "site_permission.notifications"), nil
		case DurableStorage:
			return p.sitePermissionState(DurableStorage, "site_permission.durable-storage"), nil
		case StorageAccess:
			return p.sitePermissionState(StorageAccess, "site_permission.storage-access"), nil
		case WindowPlacement:
			return p.sitePermissionState(WindowPlacement, "site_permission.window-placement"), nil
		case SpeakerSelection:
			return p.sitePermissionState(SpeakerSelection, "site_permission.speaker-selection"), nil
		case LocalFonts:
			return p.sitePermissionState(LocalFonts, "site_permission.local-fonts"), nil
		case IdleDetection:
			return p.sitePermissionState(IdleDetection, "site_permission.idle-detection"), nil
		case KeyboardLock:
			return p.sitePermissionState(KeyboardLock, "site_permission.keyboard-lock"), nil
		case PointerLock:
			return p.sitePermissionState(PointerLock, "site_permission.pointer-lock"), nil
		}
		return p.asks.answer(fmt.Sprint(a[1])), nil
	case "askPermission":
		if len(a) < 3 {
			return "denied", nil
		}
		id, kind := toIntAny(a[1]), fmt.Sprint(a[2])
		modeKey := sitePermissionModeKey(kind)
		st := p.sitePermissionState(kind, modeKey)
		if st == "granted" || st == "denied" {
			return st, nil
		}
		if p.asks == nil || p.asks.Ask == nil {
			return "prompt", nil
		}
		p.spawn(func(context.Context) {
			allowed := p.asks.ask(p.ctxOrBG(), kind)
			ans := p.sitePermissionState(kind, modeKey)
			if allowed {
				ans = "granted"
			}
			p.post(func() { _, _ = p.Runtime.Call("__permissionAsked", id, ans) })
		})
		return "pending", nil
	case "wakeLock":
		if len(a) > 1 && a[1] == "acquire" {
			p.wakeLocks.Add(1)
			return true, nil
		}
		if len(a) > 1 && a[1] == "release" {
			for {
				cur := p.wakeLocks.Load()
				if cur <= 0 || p.wakeLocks.CompareAndSwap(cur, cur-1) {
					break
				}
			}
		}
		return nil, nil
	case "rtcNew":
		cfgJSON := "{}"
		if len(a) > 1 {
			cfgJSON = fmt.Sprint(a[1])
		}
		mgr := p.ensureRTC()
		id, err := mgr.NewPeer(cfgJSON)
		if err != nil {
			return 0, nil
		}
		if p.bindWebRTC != nil {
			if berr := p.bindWebRTC(p.ctxOrBG(), mgr, strconv.Itoa(id)); berr != nil {
				p.AddConsole("warn", fmt.Sprintf("webrtc bind peer %d: %v", id, berr))
			}
		}
		return id, nil
	case "rtcCreateOffer":
		if len(a) < 2 {
			return "", nil
		}
		typ, sdp, err := p.ensureRTC().CreateOffer(toIntAny(a[1]))
		if err != nil {
			b, _ := json.Marshal(map[string]string{"error": err.Error()})
			return string(b), nil
		}
		b, _ := json.Marshal(map[string]string{"type": typ, "sdp": sdp})
		return string(b), nil
	case "rtcCreateAnswer":
		if len(a) < 2 {
			return "", nil
		}
		typ, sdp, err := p.ensureRTC().CreateAnswer(toIntAny(a[1]))
		if err != nil {
			b, _ := json.Marshal(map[string]string{"error": err.Error()})
			return string(b), nil
		}
		b, _ := json.Marshal(map[string]string{"type": typ, "sdp": sdp})
		return string(b), nil
	case "rtcSetLocal":
		if len(a) < 4 {
			return "", nil
		}
		if err := p.ensureRTC().SetLocalDescription(toIntAny(a[1]), fmt.Sprint(a[2]), fmt.Sprint(a[3])); err != nil {
			return err.Error(), nil
		}
		return "", nil
	case "rtcSetRemote":
		if len(a) < 4 {
			return "", nil
		}
		if err := p.ensureRTC().SetRemoteDescription(toIntAny(a[1]), fmt.Sprint(a[2]), fmt.Sprint(a[3])); err != nil {
			return err.Error(), nil
		}
		return "", nil
	case "rtcAddIce":
		if len(a) < 3 {
			return "", nil
		}
		if err := p.ensureRTC().AddICECandidate(toIntAny(a[1]), fmt.Sprint(a[2])); err != nil {
			return err.Error(), nil
		}
		return "", nil
	case "rtcAddTrack":
		if len(a) >= 5 {
			if err := p.ensureRTC().AddLocalTrack(toIntAny(a[1]), p.trackKind(a[2], a[3]), fmt.Sprint(a[3]), fmt.Sprint(a[4])); err != nil {
				return err.Error(), nil
			}
		}
		return nil, nil
	case "rtcAddTransceiver":
		if len(a) >= 6 {
			if err := p.ensureRTC().AddTransceiver(toIntAny(a[1]), p.trackKind(a[2], a[4]), fmt.Sprint(a[3]), fmt.Sprint(a[4]), fmt.Sprint(a[5])); err != nil {
				return err.Error(), nil
			}
		}
		return nil, nil
	case "rtcTransceivers":
		if len(a) < 2 {
			return "[]", nil
		}
		b, _ := json.Marshal(p.ensureRTC().Transceivers(toIntAny(a[1])))
		return string(b), nil
	case "rtcTransceiverWay":
		if len(a) >= 4 {
			_ = p.ensureRTC().SetSending(toIntAny(a[1]), toIntAny(a[2]), strings.HasPrefix(fmt.Sprint(a[3]), "send"))
		}
		return nil, nil
	case "rtcCreateDC":
		if len(a) < 3 {
			return 0, nil
		}
		id, err := p.ensureRTC().CreateDataChannel(toIntAny(a[1]), fmt.Sprint(a[2]))
		if err != nil {
			return 0, nil
		}
		return id, nil
	case "rtcDCSendText":
		if len(a) >= 3 && p.rtc != nil {
			_ = p.rtc.DataChannelSendText(toIntAny(a[1]), fmt.Sprint(a[2]))
		}
		return nil, nil
	case "rtcDCSendBin":
		if len(a) >= 3 && p.rtc != nil {
			if data, err := base64.StdEncoding.DecodeString(fmt.Sprint(a[2])); err == nil {
				_ = p.rtc.DataChannelSendBinary(toIntAny(a[1]), data)
			}
		}
		return nil, nil
	case "rtcDCClose":
		if len(a) >= 2 && p.rtc != nil {
			_ = p.rtc.DataChannelClose(toIntAny(a[1]))
		}
		return nil, nil
	case "rtcGetStats":
		if len(a) < 2 || p.rtc == nil {
			return "{}", nil
		}
		raw, err := p.rtc.GetStats(toIntAny(a[1]))
		if err != nil {
			return "{}", nil
		}
		return raw, nil
	case "rtcClose":
		if len(a) >= 2 && p.rtc != nil {
			p.rtc.ClosePeer(toIntAny(a[1]))
		}
		return nil, nil
	case "navigate":
		if len(a) > 1 {
			if target := strings.TrimSpace(fmt.Sprint(a[1])); isJavaScript(target) {
				by := p.Runtime
				if len(a) > 2 { // else it is that of a link
					by = by.Asks()
				}
				p.addressPlace(target)
				p.Runtime.Post(func() { p.runAddress(by, target, false) })
			} else if target != "" {
				p.leadsAnew()
				p.PendingNav, p.pendingBy = target, p.initiatedBy(nil)
				p.PendingNavReplace = len(a) == 2 && p.inPlace() // with a third it is a link's
				p.pendingNavPush = len(a) > 2
				if len(a) == 2 || a[2] == "link" {
					p.tellGoes("anchorClick", target)
				} else {
					p.tellGoes("scriptInitiated", target)
				}
			}
		}
		return nil, nil
	case "animate", "timelineNow", "timelineAt", "animateDrop", "animateCSS", "animations", "easing", "eased", "motion", "motionTold", "motionFrames", "motionDrawn", "motionCommit", "motionReplaced", "motionFrame", "motionSpied", "motionPace":
		return p.animateHost(op, a[1:]), nil
	case "warn":
		p.warnOfScript(fmt.Sprint(a[1:]...))
		return nil, nil
	case "dialog":
		if len(a) < 4 {
			return nil, nil
		}
		kind := fmt.Sprint(a[1])
		said := p.dialog(kind, fmt.Sprint(a[2]), fmt.Sprint(a[3]))
		if kind == "prompt" {
			if said.OK {
				return said.Text, nil
			}
			return nil, nil
		}
		return said.OK, nil
	case "leaveHeard":
		if p.leaveHeard != nil {
			p.leaveHeard.Store(true)
		}
		return nil, nil
	case "willHear":
		if p.breaks.Event != nil {
			if after := p.breaks.Event(fmt.Sprint(a[1]), fmt.Sprint(a[2])); after != nil {
				p.hearing = append(p.hearing, after)
				return true, nil
			}
		}
		return false, nil
	case "atPlace":
		if p.breaks.Place != nil {
			if after := p.breaks.Place(fmt.Sprint(a[1]), ""); after != nil {
				p.hearing = append(p.hearing, after)
				return true, nil
			}
		}
		return false, nil
	case "hasHeard":
		if i := len(p.hearing) - 1; i >= 0 {
			after := p.hearing[i]
			p.hearing = p.hearing[:i]
			after()
		}
		return nil, nil
	case "wheelHeard":
		if len(a) > 2 {
			p.hearWheel(toIntAny(a[1]), toIntAny(a[2]))
		}
		return nil, nil
	case "motionHeard":
		p.hearMotions()
		return nil, nil
	case "navigateReplace":
		if len(a) > 1 {
			if target := strings.TrimSpace(fmt.Sprint(a[1])); isJavaScript(target) {
				by := p.Runtime.Asks()
				p.Runtime.Post(func() { p.runAddress(by, target, false) })
			} else if target != "" {
				p.leadsAnew()
				p.PendingNav, p.pendingBy = target, p.initiatedBy(nil)
				p.PendingNavReplace = true
				p.tellGoes("scriptInitiated", target)
			}
		}
		return nil, nil
	case "reload":
		p.leadsAnew()
		p.PendingReload = true
		p.tellGoes("reload", p.URL)
		return nil, nil
	case "resetForm":
		if len(a) > 1 && p.JSDOM != nil {
			if form := p.JSDOM.Node(toIntAny(a[1])); form != nil {
				p.resetForm(form)
			}
		}
		return nil, nil
	case "formEntries": // what the controls of a form send: [name, value] or [name, the file field]
		if len(a) > 2 && p.JSDOM != nil {
			if form := p.JSDOM.Node(toIntAny(a[1])); form != nil {
				l, fields := p.controlValues(form, p.JSDOM.Node(toIntAny(a[2])))
				out := make([]any, len(l))
				for i, e := range l {
					out[i] = []any{e.name, e.value}
					if n := fields[i]; n != nil {
						id := p.JSDOM.ID(n)
						if n.IsField() {
							id = -id
						}
						out[i] = []any{e.name, id}
					}
				}
				return out, nil
			}
		}
		return nil, nil
	case "submitForm":
		if len(a) > 1 && p.JSDOM != nil {
			if form := p.JSDOM.Node(toIntAny(a[1])); form != nil {
				var submitter *dom.Node
				if len(a) > 2 {
					if sid := toIntAny(a[2]); sid > 0 {
						submitter = p.JSDOM.Node(sid)
					}
				}
				if len(a) > 3 && a[3] == true { // asked for, which takes the place of what it is about to send
					p.dontSend(form, nil)
				}
				p.queueFormSubmit(form, submitter)
			}
		}
		return nil, nil
	case "hash": // a script has gone to a fragment
		if len(a) > 1 {
			if len(a) > 2 && a[2] == true { // and sees to the scrolling itself
				n, _ := p.target(strings.TrimPrefix(fmt.Sprint(a[1]), "#"))
				p.setTarget(n)
				return true, nil
			}
			if y, ok := p.ScrollForFragment(strings.TrimPrefix(fmt.Sprint(a[1]), "#")); ok {
				if y := p.showAt(y); y != nil {
					p.ScrollWindow(p.scrollX, *y)
				}
				return true, nil
			}
		}
		return false, nil
	case "fontFace":
		if len(a) < 2 {
			return nil, nil
		}
		return p.fontHost(fmt.Sprint(a[1]), a[2:]), nil
	case "fontsPending":
		p.fontsAsked = p.fontsPending()
		return p.fontsAsked, nil
	case "downloads":
		p.tellDownloads()
		return nil, nil
	case "scrollRestoration":
		p.ScrollFree = len(a) > 1 && fmt.Sprint(a[1]) == "manual"
		if p.history != nil {
			p.step(HistoryStep{Do: HistoryManual, HistoryEntry: HistoryEntry{NavEntry: NavEntry{Manual: p.ScrollFree}}})
		}
		return nil, nil
	case "historyNow":
		return p.historyNow(), nil
	case "stop": // window.stop
		p.stop()
		return nil, nil
	case "historyGo":
		if own := toIntAny(a[1]); len(a) == 2 && p.iframeDepth == 0 {
			if own = p.joint.leads(own); own == 0 {
				return true, nil // a frame has gone instead
			}
			if a = []any{a[0], own}; p.history == nil {
				return own, nil
			}
		}
		if p.history == nil || len(a) < 2 {
			return false, nil
		}
		s := HistoryStep{Do: HistoryGo, Go: toIntAny(a[1])}
		if len(a) > 2 {
			s.Key = fmt.Sprint(a[2])
		}
		p.step(s)
		return true, nil
	case "historyAt":
		if len(a) > 2 {
			p.moveTo(fmt.Sprint(a[1]))
			p.tellWithin("fragment", "")
			if p.history != nil {
				p.step(HistoryStep{Do: HistoryAt, HistoryEntry: HistoryEntry{URL: p.URL, NavEntry: NavEntry{Key: fmt.Sprint(a[2])}}})
			}
		}
		return nil, nil
	case "historyHold": // true: a script takes the step; false: it is to be scrolled now
		p.holdScroll = len(a) > 1 && a[1] == true
		if !p.holdScroll && p.history != nil {
			p.step(HistoryStep{Do: HistoryRestore})
			return true, nil
		}
		return false, nil
	case "navState":
		if len(a) > 1 && p.history != nil {
			p.step(HistoryStep{Do: HistoryNav, HistoryEntry: HistoryEntry{NavEntry: NavEntry{Nav: fmt.Sprint(a[1])}}})
		}
		return nil, nil
	case "historyLength":
		return p.historyLength(toIntAny(a[1])), nil
	case "microtasks":
		return nil, p.Runtime.DrainMicrotasks(nil)
	case "uuid":
		return NewID(), nil
	case "pushState", "replaceState":
		if len(a) > 1 {
			next := strings.TrimSpace(fmt.Sprint(a[1]))
			here, _, _ := strings.Cut(p.URL, "#")
			at, _, _ := strings.Cut(next, "#")
			if u, err := url.Parse(next); err != nil || at != here && p.origin != "" && !p.sameOrigin(u) {
				return nil, nil // the script was told
			}
			if op == "pushState" && !p.everUsed.Load() && !p.outermost().everUsed.Load() { // Back will pass it by
				p.addIssue(Issue{Skipped: true, In: p, URL: p.Address()})
			}
			p.moveTo(next)
			if len(a) > 6 && a[6] != "" {
				p.tellWithin("fragment", fmt.Sprint(a[6]))
			} else {
				p.tellWithin("historyApi", "")
			}
			if p.history != nil && next != "" {
				e := HistoryEntry{URL: next}
				for i, to := range []*string{&e.State, &e.Key, &e.ID, &e.Nav} {
					if len(a) > i+2 {
						*to = fmt.Sprint(a[i+2])
					}
				}
				e.Manual = p.ScrollFree
				if op == "pushState" && p.iframeDepth == 0 {
					p.joint.push(jointStep{})
				}
				p.step(HistoryStep{HistoryEntry: e, Push: op == "pushState", Y: p.scrollY})
			}
		}
		return nil, nil
	}
	return nil, nil
}

// ConsumeDOMChanged reports whether JS mutated the DOM or stylesheets since the
// last layout, refreshing styles if needed and clearing the dirty flags.
func (p *Page) ConsumeDOMChanged() bool {
	if p == nil {
		return false
	}
	stale := p.stylesDirty || p.motions.restyled
	return p.takeDirty() || stale
}

// TakeDirty is ConsumeDOMChanged for a window that also calls TakeMoved:
// partial repaints recorded in TakeMoved are not reported as dirty.
func (p *Page) TakeDirty() bool {
	if p == nil {
		return false
	}
	return p.takeDirty()
}

// takeDirty is ConsumeDOMChanged for a window that asks for TakeMoved as well:
// what is in there isn't reported.
func (p *Page) takeDirty() bool {
	p.ApplyAsyncImages()
	p.FlushCanvases()
	if p.stylesDirty {
		p.RefreshStyles()
	}
	changed := p.frameDirty || p.boxDirty
	p.frameDirty, p.motions.restyled = false, false
	if p.boxDirty {
		p.lastBox = nil // the next LayoutBox lays out again
		p.boxDirty = false
	}
	if !changed {
		p.dirtyWhy = ""
	} else {
		p.drawings++
	}
	return changed
}

func (p *Page) handleIframeResource(n *dom.Node) {
	if p == nil || n == nil || p.Runtime == nil || p.JSDOM == nil {
		return
	}
	p.framedIn(n)
	if f := p.frames[n]; f != nil && f.first && f.page != nil {
		f.page.leadsAnew() // this comes after what scripts have asked for there
	}
	if n.Get("srcdoc") == "" && p.loadsLater(n, strings.TrimSpace(n.Get("src"))) {
		return
	}
	// Nothing else may keep n until it has loaded: its id alone would not. One
	// that has been taken out of the page has no document that could load.
	fireLoad := func() {
		if n.ShadowRootNode().Type == dom.TypeDocument && !p.dropped {
			_, _ = p.Runtime.Call("__dispatchEventByID", p.JSDOM.ID(n), "load", false)
		}
	}
	// The window's load comes after those of its frames.
	if !p.loaded && !isLazy(n) {
		fire := fireLoad
		p.holdLoad(1)
		fireLoad = func() {
			telling := p.telling
			fire()
			p.frameEnded(n) // before the end of the page around it, which this may be
			if telling && p.Runtime != nil {
				p.Runtime.After(0, func() { p.holdLoad(-1) })
			} else {
				p.holdLoad(-1)
			}
		}
	}
	if srcdoc := n.Get("srcdoc"); srcdoc != "" {
		p.showSrcdoc(n, fireLoad)
		return
	}
	src := strings.TrimSpace(n.Get("src"))
	p.fetchFrame(n, src, p.Referral(src, n), nil, fireLoad)
}

// showSrcdoc shows what the attribute srcdoc of the iframe n has, and calls
// fireLoad then.
func (p *Page) showSrcdoc(n *dom.Node, fireLoad func()) {
	p.sent(n)
	rt := p.Runtime
	rt.Begin()
	loader := p.frameBegins(n, aboutSrcdoc, "scriptInitiated")
	loaded := fireLoad
	fireLoad = func() {
		p.frameEnds(n, loader)
		loaded()
		p.frameEnded(n)
	}
	p.openFrame(n, frameSource{loader: loader, url: p.URL, base: p.Base, markup: n.Get("srcdoc"), referrer: p.referrerFor(p.documentURL()), origin: p.origin, inherits: true, noScripts: noFrameScripts(n)}, fireLoad, rt.Done)
}

// sent notes that the iframe n goes somewhere, which ends what it is waiting
// for, and returns that turn's number.
func (p *Page) sent(n *dom.Node) int {
	if p.bound == nil {
		p.bound = map[*dom.Node]int{}
	}
	p.bound[n]++
	return p.bound[n]
}

// noFrameScripts reports whether the sandbox of n forbids scripts.
func noFrameScripts(n *dom.Node) bool {
	return n.HasAttr("sandbox") && !hasWord(strings.ToLower(n.Get("sandbox")), "allow-scripts")
}

// fetchFrame loads the document at src into the iframe n, or the answer to
// post, and calls fireLoad then.
func (p *Page) fetchFrame(n *dom.Node, src string, from Referral, post *FormSubmission, fireLoad func()) {
	if isJavaScript(strings.TrimSpace(src)) {
		p.runInFrame(n, src, fireLoad)
		return
	}
	if f := p.frames[n]; f != nil && f.page != nil {
		f.page.leadsAnew() // this comes after what its scripts have asked for
	}
	low := strings.ToLower(src)
	if src == "" || strings.HasPrefix(low, "about:") || strings.HasPrefix(low, "javascript:") || p.fetcher == nil {
		p.leaveBlank(n)
		p.Runtime.Post(fireLoad)
		return
	}
	if fetch.SchemeOf(src) == "data" {
		src = fetch.DataAddress(src)
	}
	u, err := url.Parse(src)
	if err != nil {
		p.Runtime.Post(fireLoad)
		return
	}
	if p.Base != nil {
		u = fetch.Resolve(p.Base, u)
	}
	switch u.Scheme {
	case "http", "https", "blob", "data":
	case "file":
		if p.files { // only a file, or what is written in one, can show another
			break
		}
		p.AddNote(FromSecurity, "error", "Not allowed to load local resource: "+u.String())
		fallthrough
	default:
		p.Runtime.Post(fireLoad)
		return
	}
	if p.inItself(u.String()) { // it goes nowhere, and what else is on its way comes
		p.Runtime.Post(fireLoad)
		return
	}
	turn := p.sent(n)
	p.notLazy(n)
	why := cmp.Or(p.frameWhy, "scriptInitiated")
	p.frameWhy = ""
	if post == nil {
		p.dontSend(nil, n)
	} else {
		why = "formSubmissionPost"
	}
	loader := p.frameBegins(n, u.String(), why)
	loaded := fireLoad
	fireLoad = func() {
		p.frameEnds(n, loader)
		loaded()
		p.frameEnded(n)
	}
	// outdated reports whether n is on its way to somewhere else by now, and lets
	// go of what waits for this load, which has no event then.
	outdated := func() bool {
		f := p.frames[n]
		if p.bound[n] == turn && (f == nil || !f.first || f.page == nil || f.page.PendingNav == "") {
			return false
		}
		p.dropped = true
		fireLoad()
		p.dropped = false
		return true
	}
	csp := p.policiesFor(n)
	if csp.Upgrades() {
		u = fetch.Upgraded(u)
	}
	_, unsafe := p.secured(u, "iframe")
	if unsafe != nil {
		p.AddConsole("error", unsafe.Error())
	}
	if p.allowed(csp, fetch.CSPUse{Directive: "frame-src", URL: u}, p.askedAt(n)) != nil || unsafe != nil {
		p.Runtime.Post(func() {
			p.openFrame(n, frameSource{loader: loader, url: u.String(), origin: "null", noScripts: true}, fireLoad, func() {})
		})
		return
	}
	targetURL := u.String()
	iframeOrigin := fetch.Origin(u)
	parentOrigin, charset := p.initiator(), p.charset
	var above []string
	if p.iframeDepth > 0 && p.top != nil {
		above = append(above, fetch.Origin(p.top))
	}
	ctx := p.loading()
	if p.securePage() != nil {
		ctx = fetch.WithoutMixed(ctx)
	}
	start := time.Now()
	rt := p.Runtime
	rt.Begin()
	referrer, asks := from.Referrer, cmp.Or(from.Origin, parentOrigin)
	allow := n.Get("allow")
	ctx = p.withFrameLoad(ctx, n)
	p.spawn(func(context.Context) {
		reqHeader := make(http.Header)
		if ref := referrer; ref != "" {
			reqHeader.Set("Referer", ref)
		}
		in := NewIncoming()
		in.Files = true
		came := newArrived(in, start)
		in.most = p.fetcher.MaxBody()
		req := fetch.Request{
			Method:          http.MethodGet,
			URL:             targetURL,
			Header:          reqHeader,
			InitiatorOrigin: asks,
			Mode:            "navigate",
			Dest:            "iframe",
			FrameAllow:      allow,
			Name:            loader,
			Begun:           start,
			By:              from.By,
		}
		if post != nil {
			sent := post.Request()
			req.Method, req.Body, req.Mixed = sent.Method, sent.Body, sent.Mixed
			for k, v := range sent.Header {
				req.Header[k] = v
			}
		}
		p.spawn(func(context.Context) {
			in.fetch(came.steps.watch(ctx), req, func(ctx context.Context, r fetch.Request) (*fetch.Response, error) { return p.open(ctx, r, came) })
		})
		in.url = targetURL
		res, whole, err := in.Begin(ctx, func(head *fetch.Response, first []byte) bool {
			if isFile(head, first) {
				return false
			}
			// By now the encoding is asked for, which may be that of the page around it.
			if u, uerr := url.Parse(cmp.Or(head.URL, targetURL)); uerr == nil && fetch.Origin(u) == parentOrigin {
				in.parentCharset = cmp.Or(charset, "UTF-8")
			}
			return true
		})
		dur := time.Since(start)
		var status *fetch.StatusError
		if errors.As(err, &status) && res != nil && len(res.Body) > 0 {
			err = nil // the site's own page about it
		}
		if err != nil || res == nil {
			p.blockedIssue(err, targetURL, n)
			p.timed(targetURL, n.Tag, start, res, came.steps)
			errMsg := ""
			if err != nil {
				errMsg = err.Error()
			}
			rt.Post(func() {
				defer rt.Done()
				p.AddNetwork(NetworkEntry{
					Kind:       "iframe",
					Method:     req.Method,
					URL:        targetURL,
					DurationMS: dur.Milliseconds(),
					Error:      errMsg,
				})
				if outdated() {
					return
				}
				if err == nil {
					err = errors.New(errMsg)
				}
				if fetch.ErrorCode(err) == "ERR_ABORTED" { // only the tools do that
					p.frameStays(n, loader, loaded)
					return
				}
				p.openFrame(n, frameSource{loader: loader, began: start, url: targetURL, origin: "null", markup: "<!doctype html><html></html>", noScripts: true, failed: err}, fireLoad, func() {})
			})
			return
		}
		finalURL := targetURL
		if res.URL != "" {
			finalURL = res.URL
			if fu, uerr := url.Parse(finalURL); uerr == nil && fu.Scheme != "" && fu.Host != "" {
				iframeOrigin = fetch.Origin(fu)
			}
		}
		tell := func(dur time.Duration, size int, err error) {
			e := NetworkEntry{Kind: "iframe", Method: req.Method, URL: finalURL, Status: res.StatusCode, Request: res.Request, DurationMS: dur.Milliseconds(), Bytes: size}
			if err != nil {
				e.Error = err.Error()
			}
			p.timed(targetURL, n.Tag, start, res, came.steps)
			p.AddNetwork(e)
		}
		if whole {
			rt.Post(func() { tell(dur, len(res.Body), nil) })
		}
		if file := in.IsFile() || whole && isFile(res, res.Body) && res.StatusCode < 400; file || res.StatusCode == http.StatusNoContent || res.StatusCode == http.StatusResetContent {
			rt.Post(func() {
				defer rt.Done()
				if outdated() {
					in.Stop()
					return
				}
				if file {
					p.frameSaves(n, finalURL, req.Method, from, res, in, whole, start)
				}
				p.frameStays(n, loader, loaded)
			})
			return
		}
		source := frameSource{loader: loader, began: start, came: came, answer: res, referrer: referrer, url: finalURL, origin: iframeOrigin}
		xml := XMLType(res.Header, nil) != "" // of any kind: only a tab shows the source of one
		if ct := strings.ToLower(fetch.ContentType(res.Header)); ct == "" || xml || strings.Contains(ct, "html") {
			source.header = res.Header
			if whole {
				own := ""
				if iframeOrigin == parentOrigin {
					own = cmp.Or(charset, "UTF-8")
				}
				source.charset = documentCharset(fetch.ContentType(res.Header), finalURL, res.Body, own)
				if source.markup = decodeAs(source.charset, res.Body); strings.TrimSpace(source.markup) == "" && !xml {
					source.markup = "<html></html>" // an empty page is one too
				}
			} else { // the rest of it comes while the frame shows it
				source.incoming = in
			}
			source.referrerPolicy = res.Header.Get("Referrer-Policy")
		} else if whole && len(res.Body) > 0 { // a text, a picture or a film
			if _, own := Markup(ct, finalURL, res.Body); own {
				var o Options
				source.markup = o.ShowAnswer(res.Header, finalURL, res.Body)
				source.charset, source.view, source.mime = o.Charset, o.view, o.mime
			}
		}
		refused := refusesFrame(res.Header, finalURL, parentOrigin, above...)
		if err := p.refusesEmbedding(res.Header, finalURL); err != nil && !refused {
			refused = true
			p.blockedIssue(res.About(err), finalURL, n)
		}
		if to, err := url.Parse(finalURL); err != nil || finalURL != targetURL && p.allowed(csp, fetch.CSPUse{Directive: "frame-src", URL: to, Redirected: true}, place{}) != nil {
			refused = true
		}
		if refused {
			source.markup, source.incoming = "", nil
			in.Stop()
		}
		rt.Post(func() {
			if outdated() {
				in.Stop()
				rt.Done()
				return
			}
			source.noScripts = noFrameScripts(n)
			p.openFrame(n, source, func() {
				if refused {
					p.shutFrame(n)
				}
				fireLoad()
			}, func() {
				defer rt.Done()
				if !whole {
					tell(in.Ended())
				}
			})
		})
	})
}

// loading is the context of what the document needs to load: it ends when the
// load is stopped, while the page lives on.
func (p *Page) loading() context.Context {
	if p.loaded || p.load == nil {
		return p.ctxOrBG()
	}
	return p.load
}

func (p *Page) ctxOrBG() context.Context {
	if p != nil && p.ctx != nil {
		return p.ctx
	}
	return context.Background()
}

// FlushCanvases flushes any buffered Canvas 2D draw commands into Page.Replaced.
func (p *Page) FlushCanvases() {
	if p != nil && p.Runtime != nil {
		_, _ = p.Runtime.Call("__flushCanvases")
	}
}

func (p *Page) handleCanvasBatch(nodeID int, raw string) {
	if raw == "" || p.JSDOM == nil {
		return
	}
	n := p.JSDOM.Node(nodeID)
	if n == nil {
		return
	}
	img, ok := p.picture(n).(*image.NRGBA)
	if !ok || img == nil {
		w, h := canvasPixels(n)
		img = image.NewNRGBA(image.Rect(0, 0, w, h))
		p.setPicture(n, img)
		p.boxDirty = true
	}
	colCache := make(map[string]color.NRGBA, 16)
	parseCached := func(s string) color.NRGBA {
		if c, ok := colCache[s]; ok {
			return c
		}
		c, _, ok := css.ParseColor(s)
		if !ok {
			c = color.NRGBA{0, 0, 0, 255}
		}
		colCache[s] = c
		return c
	}
	b := img.Bounds()
	// Zero-split streaming scan over pipe-delimited 7-tuples: op|x|y|w|h|color|alpha
	pos := 0
	nextTok := func() (string, bool) {
		if pos > len(raw) {
			return "", false
		}
		idx := strings.IndexByte(raw[pos:], '|')
		if idx < 0 {
			tok := raw[pos:]
			pos = len(raw) + 1
			return tok, true
		}
		tok := raw[pos : pos+idx]
		pos += idx + 1
		return tok, true
	}
	for pos <= len(raw) {
		kTok, ok := nextTok()
		if !ok || kTok == "" {
			break
		}
		xTok, ok1 := nextTok()
		yTok, ok2 := nextTok()
		wTok, ok3 := nextTok()
		hTok, ok4 := nextTok()
		colTok, ok5 := nextTok()
		aTok, ok6 := nextTok()
		if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6) {
			break
		}
		x, _ := strconv.ParseFloat(xTok, 64)
		y, _ := strconv.ParseFloat(yTok, 64)
		w, _ := strconv.ParseFloat(wTok, 64)
		h, _ := strconv.ParseFloat(hTok, 64)
		switch kTok {
		case "1": // fillRect
			c := parseCached(colTok)
			alpha, _ := strconv.ParseFloat(aTok, 64)
			if alpha < 1 {
				if alpha < 0 {
					alpha = 0
				}
				c.A = uint8(math.Round(float64(c.A) * alpha))
			}
			skia.FillRect(img, x, y, w, h, c)
		case "2": // clearRect
			x0, y0 := max(int(math.Floor(x)), b.Min.X), max(int(math.Floor(y)), b.Min.Y)
			x1, y1 := min(int(math.Ceil(x+w)), b.Max.X), min(int(math.Ceil(y+h)), b.Max.Y)
			if x0 == b.Min.X && y0 == b.Min.Y && x1 == b.Max.X && y1 == b.Max.Y {
				clear(img.Pix)
			} else {
				for yy := y0; yy < y1; yy++ {
					off := img.PixOffset(x0, yy)
					clear(img.Pix[off : off+(x1-x0)*4])
				}
			}
		case "3": // strokeRect
			c := parseCached(colTok)
			lw, _ := strconv.ParseFloat(aTok, 64)
			if lw <= 0 {
				lw = 1
			}
			skia.FillRect(img, x, y, w, lw, c)
			skia.FillRect(img, x, y+h-lw, w, lw, c)
			skia.FillRect(img, x, y, lw, h, c)
			skia.FillRect(img, x+w-lw, y, lw, h, c)
		}
	}
}

func (p *Page) handleCanvasOp(args []any) any {
	if len(args) < 6 {
		return nil
	}
	sub := fmt.Sprint(args[0])
	n := p.JSDOM.Node(toIntAny(args[1]))
	if n == nil {
		return nil
	}
	img, ok := p.picture(n).(*image.NRGBA)
	if !ok || img == nil {
		w, h := canvasPixels(n)
		img = image.NewNRGBA(image.Rect(0, 0, w, h))
		p.setPicture(n, img)
		p.boxDirty = true
	}
	x, y, w, h := toFloatAny(args[2]), toFloatAny(args[3]), toFloatAny(args[4]), toFloatAny(args[5])
	switch sub {
	case "fillRect":
		colStr := "#000000"
		alpha := 1.0
		if len(args) > 6 {
			colStr = fmt.Sprint(args[6])
		}
		if len(args) > 7 {
			alpha = toFloatAny(args[7])
		}
		c, _, ok := css.ParseColor(colStr)
		if !ok {
			c = color.NRGBA{0, 0, 0, 255}
		}
		if alpha < 1 {
			if alpha < 0 {
				alpha = 0
			}
			c.A = uint8(math.Round(float64(c.A) * alpha))
		}
		skia.FillRect(img, x, y, w, h, c)
	case "clearRect":
		x0, y0 := max(int(math.Floor(x)), 0), max(int(math.Floor(y)), 0)
		x1, y1 := min(int(math.Ceil(x+w)), img.Bounds().Max.X), min(int(math.Ceil(y+h)), img.Bounds().Max.Y)
		for py := y0; py < y1; py++ {
			for px := x0; px < x1; px++ {
				off := img.PixOffset(px, py)
				img.Pix[off], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3] = 0, 0, 0, 0
			}
		}
	case "strokeRect":
		colStr := "#000000"
		lw := 1.0
		if len(args) > 6 {
			colStr = fmt.Sprint(args[6])
		}
		if len(args) > 7 {
			lw = toFloatAny(args[7])
		}
		if lw <= 0 {
			lw = 1
		}
		c, _, ok := css.ParseColor(colStr)
		if !ok {
			c = color.NRGBA{0, 0, 0, 255}
		}
		skia.FillRect(img, x, y, w, lw, c)
		skia.FillRect(img, x, y+h-lw, w, lw, c)
		skia.FillRect(img, x, y, lw, h, c)
		skia.FillRect(img, x+w-lw, y, lw, h, c)
	}
	return nil
}

func toIntAny(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int32:
		return int(x)
	case int64:
		return int(x)
	case uint32:
		return int(x)
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return 0
}

func (p *Page) ensureRTC() *webrtc.Manager {
	if p.rtc == nil {
		rt := p.Runtime
		p.rtc = webrtc.NewManager(webrtc.Callbacks{
			OnICECandidate: func(pcID int, candJSON string) {
				if rt != nil {
					rt.Post(func() { _, _ = rt.Call("__rtcIce", pcID, candJSON) })
				}
			},
			OnStateChange: func(pcID int, connState, iceState, iceGather, sigState string) {
				if rt != nil {
					rt.Post(func() { _, _ = rt.Call("__rtcState", pcID, connState, iceState, iceGather, sigState) })
				}
			},
			OnDataChannel: func(pcID, dcID int, label string) {
				if rt != nil {
					rt.Post(func() { _, _ = rt.Call("__rtcDC", pcID, dcID, label) })
				}
			},
			OnDataChannelOpen: func(dcID int) {
				if rt != nil {
					rt.Post(func() { _, _ = rt.Call("__rtcDCOpen", dcID) })
				}
			},
			OnDataChannelMessage: func(dcID int, isBinary bool, data []byte) {
				if rt != nil {
					if isBinary {
						b64 := base64.StdEncoding.EncodeToString(data)
						rt.Post(func() { _, _ = rt.Call("__rtcDCMsg", dcID, true, b64) })
					} else {
						msg := string(data)
						rt.Post(func() { _, _ = rt.Call("__rtcDCMsg", dcID, false, msg) })
					}
				}
			},
			OnDataChannelClose: func(dcID int) {
				if rt != nil {
					rt.Post(func() { _, _ = rt.Call("__rtcDCClose", dcID) })
				}
			},
			OnTrack: func(pcID int, trackID, kind, streamID string) {
				if rt != nil {
					rt.Post(func() { _, _ = rt.Call("__rtcTrack", pcID, trackID, kind, streamID) })
				}
			},
		})
		ctx := p.ctxOrBG()
		p.rtc.SetOffline(func() bool { return fetch.Peerless(ctx) })
		p.rtcSend.Store(p.rtc)
	}
	return p.rtc
}

func toBoolAny(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int:
		return x != 0
	case int32:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x == "true" || x == "1"
	}
	return false
}

func toFloatAny(v any) float64 {
	switch x := v.(type) {
	case int:
		return float64(x)
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case uint32:
		return float64(x)
	case float64:
		return x
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	}
	return 0
}

// documentURL is the URL of the document itself, which is what browsers send
// as the referrer: not its <base href>, which only resolves relative URLs.
// siteURL is the address that stands for the site of the document at u, which
// may have none of its own, as about:blank.
func (p *Page) siteURL(u *url.URL) *url.URL {
	if u == nil || u.Scheme != "http" && u.Scheme != "https" {
		if own, err := url.Parse(p.origin + "/"); err == nil && p.origin != "" {
			return own
		}
	}
	return u
}

// sameSite reports whether cookies kept to a site go with what the page asks
// of u.
func (p *Page) sameSite(u *url.URL) bool {
	own, err := url.Parse(p.origin)
	return err == nil && !p.crossSiteFrame && fetch.SameSite(own, u)
}

func (p *Page) documentURL() *url.URL {
	if u, err := url.Parse(p.URL); err == nil && u.Scheme != "" {
		return u
	}
	return p.Base
}

// referrerPolicy is the document's effective Referrer Policy: the last valid
// <meta name="referrer"> in the document (scripts may add one), else the
// response's Referrer-Policy header, else "" (Chromium's default).
func (p *Page) referrerPolicy() string {
	if p.bodyPolicy != "" {
		return p.bodyPolicy
	}
	if p.Doc != nil {
		if v := metaPolicy(p.Doc.First("head"), nil); v != "" {
			return v
		}
	}
	return p.respRefPolicy
}

// metaPolicy is the last valid <meta name="referrer"> in root, leaving out
// what is in skip.
func metaPolicy(root, skip *dom.Node) (policy string) {
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if n == nil || n == skip {
			return
		}
		if n.Type == dom.TypeElement && n.Tag == "meta" && strings.EqualFold(strings.TrimSpace(n.Get("name")), "referrer") {
			if v := fetch.ParseReferrerPolicy(n.Get("content")); v != "" {
				policy = v
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	return policy
}

// referrerFor is the Referer header a request from this document to target
// carries ("" for none).
func (p *Page) referrerFor(target *url.URL) string {
	return p.docNow().referrerFor(target)
}
