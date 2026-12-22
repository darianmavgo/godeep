package content

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
)

func (p *Page) ensureModuleLoader() {
	if p.esmLoaded != nil {
		return
	}
	p.esmLoaded = map[string]bool{}
	p.esmImporter = map[string]string{}
	p.loadImportMaps()
	p.Runtime.SetModuleLoader(
		func(moduleName string) (string, error) {
			if p.skipExternalScripts {
				return "", nil
			}
			ctx := p.ctxOrBG()
			start := time.Now()
			modEl := &dom.Node{Tag: "script", Attr: map[string]string{"type": "module"}}
			importer := p.esmImporter[moduleName]
			b, err := p.fetchSubresourceWithReferrer(ctx, moduleName, "script", modEl, "*/*", scriptTimeout, importer)
			dur := time.Since(start)
			var modOrigin, modReferer string
			if u, perr := url.Parse(moduleName); perr == nil && p.Base != nil {
				abs := p.Base.ResolveReference(u)
				if importer != "" {
					if ru, rerr := url.Parse(importer); rerr == nil && ru.Scheme != "" {
						modReferer = fetch.ReferrerForPolicy(p.respRefPolicy, ru, abs)
					}
				}
				if modReferer == "" {
					modReferer = p.referrerFor(abs)
				}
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
			return strings.ReplaceAll(string(b), "import.meta.url", strconv.Quote(moduleName)), nil
		},
		func(baseName, moduleName string) (string, error) {
			resolved := p.resolveModuleSpec(baseName, moduleName)
			if resolved != "" && baseName != "" && (strings.HasPrefix(baseName, "http://") || strings.HasPrefix(baseName, "https://")) {
				p.esmImporter[resolved] = baseName
			}
			return resolved, nil
		},
	)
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
	if p.esmBase != "" {
		if bu, err := url.Parse(p.esmBase); err == nil && bu.Scheme != "" {
			return bu.ResolveReference(su).String()
		}
	}
	if p.Base != nil {
		return p.Base.ResolveReference(su).String()
	}
	return spec
}

// executeESModule evaluates an ES2023 module natively in QuickJS with full
// support for static/dynamic import, export, live bindings, circular modules,
// top-level await, and import.meta.
func (p *Page) executeESModule(ctx context.Context, code, modURL string) error {
	if p == nil || p.Runtime == nil || strings.TrimSpace(code) == "" {
		return nil
	}
	p.ensureModuleLoader()
	if modURL != "" && strings.Contains(modURL, "://") {
		p.esmBase = modURL
	}
	p.ScriptsRun++
	if modURL != "" {
		code = strings.ReplaceAll(code, "import.meta.url", strconv.Quote(modURL))
	} else if p.URL != "" {
		code = strings.ReplaceAll(code, "import.meta.url", strconv.Quote(p.URL))
	}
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
