package content

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"godeep/pkg/web/dom"
)

// moduleWait is how long the goroutine that draws the window waits for a
// script: V8 asks for modules one after the other, and waits for each.
const moduleWait = 4 * time.Second

// brief bounds ctx by moduleWait if this goroutine draws the window: the page
// is shown, or it is a frame that loads in the turns of the page around it.
func (p *Page) brief(ctx context.Context) (context.Context, context.CancelFunc) {
	if p.shown || p.turn != nil {
		return context.WithTimeout(ctx, moduleWait)
	}
	return ctx, func() {}
}

func (p *Page) ensureModuleLoader() {
	if p.esmLoaded != nil {
		return
	}
	p.esmLoaded = map[string]bool{}
	p.esmImporter = map[string]string{}
	p.Runtime.DocumentURL = p.URL
	p.loadImportMaps()
	p.Runtime.SetModuleLoader(
		func(moduleName string) (string, error) {
			if p.skipExternalScripts {
				return "", nil
			}
			ctx, cancel := p.brief(p.loading())
			defer cancel()
			start := time.Now()
			modEl := &dom.Node{Tag: "script", Attr: map[string]string{"type": "module"}}
			if sf := p.esmPrefetch[moduleName]; sf != nil {
				delete(p.esmPrefetch, moduleName)
				select {
				case <-sf.done:
					return p.moduleLoaded(moduleName, sf.body, sf.err, sf.dur)
				case <-ctx.Done():
					return p.moduleLoaded(moduleName, nil, context.Cause(ctx), time.Since(start))
				}
			}
			// ES module imports inherit the document's Referer under its Referrer-Policy
			// (matching Chromium on cross-origin CDN chunk loads).
			b, err := p.fetchSubresource(ctx, moduleName, "script", p.from(modEl), "*/*")
			return p.moduleLoaded(moduleName, b, err, time.Since(start))
		},
		func(baseName, moduleName string) (string, error) {
			resolved := p.resolveModuleSpec(baseName, moduleName)
			if resolved != "" && baseName != "" && (strings.HasPrefix(baseName, "http://") || strings.HasPrefix(baseName, "https://")) {
				p.esmImporter[resolved] = baseName
			}
			return resolved, nil
		},
	)
	p.Runtime.ModulePrefetch = p.prefetchModules
}

// prefetchModules starts fetching modules at once, for the loader to pick up.
func (p *Page) prefetchModules(urls []string) {
	if p.skipExternalScripts || p.spawn == nil {
		return
	}
	if p.esmPrefetch == nil {
		p.esmPrefetch = map[string]*scriptFetch{}
	}
	ctx := p.loading()
	from := p.from(&dom.Node{Tag: "script", Attr: map[string]string{"type": "module"}})
	for _, u := range urls {
		if p.esmPrefetch[u] == nil && !strings.HasPrefix(u, "data:") {
			p.esmPrefetch[u] = p.fetchScript(ctx, u, from)
		}
	}
}

// moduleLoaded records the fetch of a module and returns its source.
func (p *Page) moduleLoaded(moduleName string, b []byte, err error, dur time.Duration) (string, error) {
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
		Bytes:      len(b),
		Origin:     modOrigin,
		Referer:    modReferer,
	})
	p.ScriptsRun++
	return string(b), nil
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

func (p *Page) resolveModuleSpec(baseName, spec string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ""
	}
	if len(p.importMap) > 0 {
		if mapped, ok := p.importMap[spec]; ok && mapped != "" {
			spec = mapped
		} else {
			// Longest prefix match for trailing-slash importmap entries (e.g. "@pkg/": "https://.../").
			bestLen := 0
			bestMapped := ""
			for k, v := range p.importMap {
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
	if p.Base != nil {
		return p.Base.ResolveReference(su).String()
	}
	return spec
}

// executeESModule evaluates a module script. modURL is its URL, or a name
// for an inline module, which has the page's URL as import.meta.url.
func (p *Page) executeESModule(ctx context.Context, code, modURL string) error {
	if p == nil || p.Runtime == nil || strings.TrimSpace(code) == "" {
		return nil
	}
	p.ensureModuleLoader()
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
