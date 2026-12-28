package content

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/v8/ast"

	"godeep/pkg/web/fetch"
)

// moduleFiles are the modules a page has downloaded, or is downloading. The
// engine asks for modules one after the other, on the goroutine that has the
// page and may draw the window. So a module and all it imports are downloaded
// first (moduleWalk), and the engine then finds them here.
type moduleFiles struct {
	mu     sync.Mutex
	m      map[string]*moduleFile // by moduleKey
	failed error                  // the last download that did
}

type moduleFile struct {
	done    chan struct{} // the rest is there once it is closed
	src     string
	err     error
	dur     time.Duration
	imports []ast.ModuleRequest
	policy  string // the referrer policy of what it imports
	origin  string // the headers it was asked for with
	referer string
	at      string // where it came from, after any redirect
}

// moduleText reads b as UTF-8, which all modules are.
func moduleText(b []byte) string {
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	if utf8.Valid(b) {
		return string(b)
	}
	var s strings.Builder
	for _, r := range string(b) { // which gives U+FFFD for what isn't
		s.WriteRune(r)
	}
	return s.String()
}

func moduleKey(url, kind string) string { return url + "\x00" + kind }

// moduleWalk downloads modules and everything they import, all at once.
type moduleWalk struct {
	p     *Page
	ctx   context.Context
	from  fetchFrom
	names *moduleNames
	base  *url.URL

	watched   bool   // by the developer tools
	page      string // the address of the page, whose inline scripts have none
	line, col int    // where the text of the inline script starts in it, from 0

	mu   sync.Mutex
	seen map[string]bool
	left int
	done chan struct{} // closed when all is there, or something failed
	over bool
	err  error
}

// failure is why the walk failed, once it is done; nil if it did not.
func (w *moduleWalk) failure() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// walkModules starts a walk, for the script element el or nil; finished must be called once its roots are named.
func (p *Page) walkModules(nonce string, el *dom.Node) *moduleWalk {
	p.ensureModuleLoader()
	from := p.fromModule(nonce)
	if el != nil { // what it imports is asked for as it was
		e := p.from(el)
		from.cors, from.crossorigin, from.policy = e.cors, e.crossorigin, e.policy
	}
	w := &moduleWalk{p: p, ctx: p.loading(), names: &p.names, base: p.Base, seen: map[string]bool{}, left: 1, done: make(chan struct{}),
		from: from, watched: fetch.Watching(p.ctxOrBG()), page: p.Address()}
	if el != nil && p.fromParser(el) {
		w.line, w.col = int(el.Line), int(el.Col)
	}
	return w
}

// fetchImports downloads what the module src at modURL needs. The walk is
// done when it can run, or when it can't. Only the page's goroutine may call
// it.
func (p *Page) fetchImports(src, modURL, nonce string, el *dom.Node) *moduleWalk {
	w := p.walkModules(nonce, el)
	p.spawn(func(context.Context) { w.root(src, modURL, "") })
	return w
}

// root names the module src at modURL as the only one the walk starts with. policy
// is the Referrer-Policy it came with, if it had one.
func (w *moduleWalk) root(src, modURL, policy string) {
	f := &moduleFile{done: make(chan struct{}), src: src, imports: importsOf(src), policy: cmp.Or(policy, w.from.policy)}
	close(f.done)
	if strings.Contains(modURL, ":") { // else the name of an inline script
		key, all := moduleKey(modURL, ""), &w.p.modules
		w.seen[key] = true
		all.mu.Lock()
		if all.m[key] == nil {
			all.m[key] = f
		}
		all.mu.Unlock()
	}
	w.follow(modURL, f)
	w.finished(nil)
}

// fetchModule downloads the module at address, for import() in the
// script by.
func (p *Page) fetchModule(by, address, kind string) <-chan struct{} {
	w := p.walkModules(p.scriptNonce, nil)
	policy := w.from.policy
	p.modules.mu.Lock()
	if f := p.modules.m[moduleKey(by, "")]; f != nil {
		select {
		case <-f.done:
			policy = f.policy
		default:
		}
	}
	p.modules.mu.Unlock()
	w.want(address, kind, by, policy, w.from.by)
	w.finished(nil)
	return w.done
}

// want adds the module at address, which the script by imports under its referrer
// policy.
func (w *moduleWalk) want(address, kind, by, policy string, asks *fetch.Initiator) {
	key := moduleKey(address, kind)
	w.mu.Lock()
	seen := w.seen[key]
	if !seen {
		w.seen[key] = true
		w.left++
	}
	w.mu.Unlock()
	if seen {
		return
	}
	f := w.file(address, kind, by, policy, asks)
	then := func() {
		if f.err == nil {
			w.follow(address, f)
		}
		w.finished(f.err)
	}
	select {
	case <-f.done:
		then()
	default:
		w.p.spawn(func(context.Context) {
			<-f.done
			then()
		})
	}
}

func (w *moduleWalk) follow(address string, f *moduleFile) {
	for _, r := range f.imports {
		// The engine tells of a name that means nothing.
		if u, err := w.names.resolve(address, r.Specifier, w.base); err == nil {
			var by *fetch.Initiator
			if w.watched {
				before := f.src[:min(max(0, r.Pos), len(f.src))]
				by = &fetch.Initiator{Type: "script", URL: address, Line: strings.Count(before, "\n") + 1,
					Col: len(utf16.Encode([]rune(before[strings.LastIndexByte(before, '\n')+1:]))) + 1, Blocks: "NonBlocking"}
				if !strings.Contains(address, ":") {
					if by.URL = w.page; by.Line == 1 {
						by.Col += w.col
					}
					by.Line += w.line
				}
			}
			w.want(u, r.Type, address, f.policy, by)
		}
	}
}

// finished ends one of the downloads.
func (w *moduleWalk) finished(err error) {
	if err != nil {
		w.p.modules.mu.Lock()
		w.p.modules.failed = err
		w.p.modules.mu.Unlock()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.left--; (w.left == 0 || err != nil) && !w.over {
		w.over, w.err = true, err
		close(w.done)
	}
}

// file returns the module at address, whose download it starts if there is none.
// One that failed is tried again.
func (w *moduleWalk) file(address, kind, by, policy string, asks *fetch.Initiator) *moduleFile {
	all, key := &w.p.modules, moduleKey(address, kind)
	all.mu.Lock()
	defer all.mu.Unlock()
	if f := all.m[key]; f != nil {
		select {
		case <-f.done:
			if f.err == nil {
				return f
			}
		default:
			return f
		}
	}
	f := &moduleFile{done: make(chan struct{})}
	all.m[key] = f
	get := func(context.Context) {
		defer close(f.done)
		start := time.Now()
		from := w.from
		from.integrity, from.policy, from.kind = w.names.integrityOf(address), policy, kind
		from.by = asks
		if u, err := url.Parse(by); err == nil && u.Scheme != "" { // else an inline script
			from.doc.url = u
		} else {
			from.doc.url = w.base
		}
		b, meta, err := w.p.fetchSubresourceWithMeta(w.ctx, address, "script", from, "*/*", "", "", false)
		f.policy, f.origin, f.referer, f.at = cmp.Or(meta.ReferrerPolicy, policy), meta.Origin, meta.Referer, cmp.Or(meta.URL, address)
		f.src, f.err, f.dur = moduleText(b), err, time.Since(start)
		if err == nil && kind == "" {
			f.imports = importsOf(f.src)
		}
	}
	if strings.HasPrefix(address, "blob:") {
		get(w.ctx) // it is in memory, and the script may take it back right away
	} else {
		w.p.spawn(get)
	}
	return f
}

// importsOf lists what the module src imports: nothing if it has an error,
// which the engine then reports.
func importsOf(src string) (l []ast.ModuleRequest) {
	defer func() {
		if recover() != nil { // a bug in the parser: the engine meets it too, and contains it
			l = nil
		}
	}()
	prog, err := ast.ParseModule(src)
	if err != nil {
		return nil
	}
	return prog.Module.Requests
}

func (p *Page) ensureModuleLoader() {
	if p.modules.m != nil {
		return
	}
	p.modules.m = map[string]*moduleFile{}
	p.Runtime.DocumentURL = p.Address()
	p.Runtime.InlineBase = func() string {
		if p.Base != nil {
			return p.Base.String()
		}
		return p.URL
	}
	p.Runtime.SetModuleLoader(
		func(address, kind string) (string, error) {
			if p.skipExternalScripts {
				return "", nil
			}
			p.modules.mu.Lock()
			f, failed := p.modules.m[moduleKey(address, kind)], p.modules.failed
			p.modules.mu.Unlock()
			if failed == nil {
				failed = errors.New("it was not downloaded")
			}
			if f == nil {
				return "", failed
			}
			select {
			case <-f.done:
				src, err := p.moduleLoaded(address, f)
				if u, bad := url.Parse(f.at); kind == "css" && err == nil && bad == nil {
					if p.cssReferrers == nil {
						p.cssReferrers = map[string]cssReferrer{}
					}
					if p.sheets.modules == nil {
						p.sheets.modules = map[string]string{}
					}
					p.sheets.modules[address] = src
					src = rewriteStylesheetURLs(strings.ReplaceAll(src, "\x00", "\ufffd"), u, f.policy, p.cssReferrers)
				}
				return src, err
			default: // another one failed first
				return "", failed
			}
		},
		func(baseName, moduleName string) (string, error) {
			if baseName == p.Address() { // a script in the page
				baseName = ""
			}
			return p.names.resolve(baseName, moduleName, p.Base)
		},
	)
	p.Runtime.PrepareModule = func(by, address, kind string, ready func()) {
		if p.skipExternalScripts {
			ready()
			return
		}
		if by == p.Address() {
			by = p.URL // of which about:srcdoc is a part
		}
		done := p.fetchModule(by, address, kind)
		p.spawn(func(context.Context) {
			<-done
			p.logScript(address)
			ready()
		})
	}
}

// moduleLoaded records the fetch of a module and returns its source.
func (p *Page) moduleLoaded(moduleName string, f *moduleFile) (string, error) {
	if f.err != nil {
		p.AddNetwork(NetworkEntry{
			Kind:       "script",
			Method:     "GET",
			URL:        moduleName,
			Status:     statusOf(f.err),
			Request:    requestOf(f.err),
			DurationMS: f.dur.Milliseconds(),
			Error:      f.err.Error(),
			Origin:     f.origin,
			Referer:    f.referer,
		})
		return "", f.err
	}
	p.AddNetwork(NetworkEntry{
		Kind:       "script",
		Method:     "GET",
		URL:        moduleName,
		Status:     200,
		DurationMS: f.dur.Milliseconds(),
		Bytes:      len(f.src),
		Origin:     f.origin,
		Referer:    f.referer,
	})
	p.ScriptsRun++
	return f.src, nil
}

// executeESModule evaluates a module script. modURL is its URL, or a name
// for an inline module, which has the page's URL as import.meta.url.
func (p *Page) executeESModule(code, modURL string, line, col int) error {
	if p == nil || p.Runtime == nil {
		return nil
	}
	p.ScriptsRun++
	p.logScript(modURL)
	defer p.stopsAt("scriptFirstStatement", "")()
	return p.Runtime.EvalModuleAt(code, modURL, line, col)
}

func resolveModuleURL(baseURL, spec string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ""
	}
	su, err := url.Parse(spec)
	if err != nil {
		return spec
	}
	if su.IsAbs() {
		return su.String()
	}
	if baseURL != "" {
		if bu, err := url.Parse(baseURL); err == nil {
			return fetch.Resolve(bu, su).String()
		}
	}
	return spec
}
