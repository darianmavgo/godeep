package content

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/ast"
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
}

func moduleKey(url, kind string) string { return url + "\x00" + kind }

// moduleWalk downloads modules and everything they import, all at once.
type moduleWalk struct {
	p     *Page
	ctx   context.Context
	from  fetchFrom
	names moduleNames

	mu   sync.Mutex
	seen map[string]bool
	left int
	done chan struct{} // closed when all is there, or something failed
	over bool
}

// walkModules starts a walk; finished must be called once its roots are named.
func (p *Page) walkModules() *moduleWalk {
	p.ensureModuleLoader()
	return &moduleWalk{p: p, ctx: p.loading(), names: p.moduleNames(), seen: map[string]bool{}, left: 1, done: make(chan struct{}),
		from: p.from(&dom.Node{Tag: "script", Attr: map[string]string{"type": "module"}})}
}

// fetchImports downloads what the module src at modURL needs. The channel is
// closed when it can run, or when it can't. Only the page's goroutine may call
// it.
func (p *Page) fetchImports(src, modURL string) <-chan struct{} {
	w := p.walkModules()
	p.spawn(func(context.Context) { w.root(src, modURL) })
	return w.done
}

// root names the module src at modURL as the only one the walk starts with.
func (w *moduleWalk) root(src, modURL string) {
	f := &moduleFile{done: make(chan struct{}), src: src, imports: importsOf(src)}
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

// fetchModule downloads the module at address, for import().
func (p *Page) fetchModule(address, kind string) <-chan struct{} {
	w := p.walkModules()
	w.want(address, kind)
	w.finished(nil)
	return w.done
}

func (w *moduleWalk) want(address, kind string) {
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
	f := w.file(address, kind)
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
		if u := w.names.resolve(address, r.Specifier); u != "" {
			w.want(u, r.Type)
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
		w.over = true
		close(w.done)
	}
}

// file returns the module at address, whose download it starts if there is none.
// One that failed is tried again.
func (w *moduleWalk) file(address, kind string) *moduleFile {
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
		b, err := w.p.fetchSubresource(w.ctx, address, "script", w.from, "*/*")
		f.src, f.err, f.dur = string(b), err, time.Since(start)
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
	p.Runtime.DocumentURL = p.URL
	p.loadImportMaps()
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
				return p.moduleLoaded(address, f.src, f.err, f.dur)
			default: // another one failed first
				return "", failed
			}
		},
		func(baseName, moduleName string) (string, error) {
			return p.moduleNames().resolve(baseName, moduleName), nil
		},
	)
	p.Runtime.PrepareModule = func(address, kind string, ready func()) {
		if p.skipExternalScripts {
			ready()
			return
		}
		done := p.fetchModule(address, kind)
		p.spawn(func(context.Context) {
			<-done
			ready()
		})
	}
}

// moduleLoaded records the fetch of a module and returns its source.
func (p *Page) moduleLoaded(moduleName string, src string, err error, dur time.Duration) (string, error) {
	var modOrigin, modReferer string
	if u, perr := url.Parse(moduleName); perr == nil && p.Base != nil {
		abs := p.Base.ResolveReference(u)
		modReferer = p.referrerFor(abs)
		if !strings.EqualFold(abs.Scheme+"://"+abs.Host, p.origin) && p.origin != "" {
			modOrigin = p.origin
		}
	}
	if err != nil {
		p.AddNetwork(NetworkEntry{
			Kind:       "script",
			Method:     "GET",
			URL:        moduleName,
			Status:     0,
			DurationMS: dur.Milliseconds(),
			Error:      err.Error(),
			Origin:     modOrigin,
			Referer:    modReferer,
		})
		return "", err
	}
	p.AddNetwork(NetworkEntry{
		Kind:       "script",
		Method:     "GET",
		URL:        moduleName,
		Status:     200,
		DurationMS: dur.Milliseconds(),
		Bytes:      len(src),
		Origin:     modOrigin,
		Referer:    modReferer,
	})
	p.ScriptsRun++
	return src, nil
}

func (p *Page) loadImportMaps() {
	if p.Doc == nil {
		return
	}
	p.Doc.Walk(func(n *dom.Node) {
		if n.Type != dom.TypeElement || n.Tag != "script" {
			return
		}
		if !strings.EqualFold(strings.TrimSpace(n.Get("type")), "importmap") {
			return
		}
		var im struct {
			Imports map[string]string `json:"imports"`
		}
		if err := json.Unmarshal([]byte(n.TextContent()), &im); err == nil && len(im.Imports) > 0 {
			if p.importMap == nil {
				p.importMap = make(map[string]string, len(im.Imports))
			}
			for k, v := range im.Imports {
				p.importMap[k] = v
			}
		}
	})
}

// moduleNames is what the names of modules mean on a page.
type moduleNames struct {
	imports map[string]string // the import map
	base    *url.URL
}

func (p *Page) moduleNames() moduleNames { return moduleNames{p.importMap, p.Base} }

// resolve gives the address of the module that spec names in the one at baseName.
func (m moduleNames) resolve(baseName, spec string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ""
	}
	if len(m.imports) > 0 {
		if mapped, ok := m.imports[spec]; ok && mapped != "" {
			spec = mapped
		} else {
			// Longest prefix match for trailing-slash importmap entries (e.g. "@pkg/": "https://.../").
			bestLen := 0
			bestMapped := ""
			for k, v := range m.imports {
				if strings.HasSuffix(k, "/") && strings.HasPrefix(spec, k) && len(k) > bestLen {
					bestLen = len(k)
					bestMapped = v + spec[len(k):]
				}
			}
			if bestMapped != "" {
				spec = bestMapped
			}
		}
	}
	su, err := url.Parse(spec)
	if err != nil {
		return spec
	}
	if su.IsAbs() {
		return su.String()
	}
	if baseName != "" && !strings.HasPrefix(baseName, "<") {
		if bu, err := url.Parse(baseName); err == nil && bu.Scheme != "" {
			return bu.ResolveReference(su).String()
		}
	}
	if m.base != nil {
		return m.base.ResolveReference(su).String()
	}
	return spec
}

// executeESModule evaluates a module script. modURL is its URL, or a name
// for an inline module, which has the page's URL as import.meta.url.
func (p *Page) executeESModule(code, modURL string) error {
	if p == nil || p.Runtime == nil || strings.TrimSpace(code) == "" {
		return nil
	}
	p.ScriptsRun++
	return p.Runtime.EvalModule(code, modURL)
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
			return bu.ResolveReference(su).String()
		}
	}
	return spec
}
