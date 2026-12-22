package js

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var (
	reImportNamed   = regexp.MustCompile(`(?m)^\s*import\s*\{([^}]+)\}\s*from\s*['"]([^'"]+)['"]\s*;?`)
	reImportDefault = regexp.MustCompile(`(?m)^\s*import\s+([A-Za-z_$][\w$]*)\s+from\s*['"]([^'"]+)['"]\s*;?`)
	reImportStar    = regexp.MustCompile(`(?m)^\s*import\s*\*\s*as\s+([A-Za-z_$][\w$]*)\s+from\s*['"]([^'"]+)['"]\s*;?`)
	reImportSide    = regexp.MustCompile(`(?m)^\s*import\s*['"]([^'"]+)['"]\s*;?`)
	reExportDefault = regexp.MustCompile(`(?m)\bexport\s+default\s+`)
	reExportVar     = regexp.MustCompile(`(?m)\bexport\s+(let|const|var)\s+([A-Za-z_$][\w$]*)`)
	reExportFunc    = regexp.MustCompile(`(?m)\bexport\s+(async\s+)?function(\s*\*)?\s+([A-Za-z_$][\w$]*)`)
	reExportClass   = regexp.MustCompile(`(?m)\bexport\s+class\s+([A-Za-z_$][\w$]*)`)
	reExportList    = regexp.MustCompile(`(?m)\bexport\s*\{([^}]+)\}\s*;?`)
)

// evalESModule loads, links, and evaluates an ES module graph on r.v8iso with
// live export bindings (getter-backed namespace objects).
func (r *Runtime) evalESModule(ctx context.Context, src, modName string) error {
	if r.modCache == nil {
		r.modCache = make(map[string]bool)
	}
	if modName != "" && r.modCache[modName] {
		return nil
	}
	if modName != "" {
		r.modCache[modName] = true
	}

	type liveBinding struct {
		local  string
		nsVar  string
		export string
	}
	var depCode strings.Builder
	var live []liveBinding
	depIdx := 0

	loadDep := func(spec string) (string, error) {
		resolved := spec
		if r.modNormalize != nil {
			if n, err := r.modNormalize(modName, spec); err == nil && n != "" {
				resolved = n
			}
		}
		if !r.modCache[resolved] && r.modLoader != nil {
			depSrc, err := r.modLoader(resolved)
			if err != nil {
				return "", err
			}
			if err := r.evalESModule(ctx, depSrc, resolved); err != nil {
				return "", err
			}
		}
		depIdx++
		nsVar := fmt.Sprintf("__esm_dep_%d", depIdx)
		qRes, _ := json.Marshal(resolved)
		fmt.Fprintf(&depCode, "const %s = (globalThis.__esmRegistry && globalThis.__esmRegistry[%s]) || {};\n", nsVar, string(qRes))
		return nsVar, nil
	}

	body := src
	var loadErr error

	// 1. import * as ns from 'spec'
	body = reImportStar.ReplaceAllStringFunc(body, func(m string) string {
		if loadErr != nil {
			return ""
		}
		sm := reImportStar.FindStringSubmatch(m)
		nsVar, err := loadDep(sm[2])
		if err != nil {
			loadErr = err
			return ""
		}
		fmt.Fprintf(&depCode, "const %s = %s;\n", sm[1], nsVar)
		return ""
	})
	if loadErr != nil {
		return loadErr
	}

	// 2. import { a, b as c } from 'spec'
	body = reImportNamed.ReplaceAllStringFunc(body, func(m string) string {
		if loadErr != nil {
			return ""
		}
		sm := reImportNamed.FindStringSubmatch(m)
		nsVar, err := loadDep(sm[2])
		if err != nil {
			loadErr = err
			return ""
		}
		for _, part := range strings.Split(sm[1], ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			expName, localName := part, part
			if fields := strings.Fields(part); len(fields) == 3 && fields[1] == "as" {
				expName, localName = fields[0], fields[2]
			}
			live = append(live, liveBinding{local: localName, nsVar: nsVar, export: expName})
		}
		return ""
	})
	if loadErr != nil {
		return loadErr
	}

	// 3. import def from 'spec'
	body = reImportDefault.ReplaceAllStringFunc(body, func(m string) string {
		if loadErr != nil {
			return ""
		}
		sm := reImportDefault.FindStringSubmatch(m)
		nsVar, err := loadDep(sm[2])
		if err != nil {
			loadErr = err
			return ""
		}
		live = append(live, liveBinding{local: sm[1], nsVar: nsVar, export: "default"})
		return ""
	})
	if loadErr != nil {
		return loadErr
	}

	// 4. import 'spec'
	body = reImportSide.ReplaceAllStringFunc(body, func(m string) string {
		if loadErr != nil {
			return ""
		}
		sm := reImportSide.FindStringSubmatch(m)
		if _, err := loadDep(sm[1]); err != nil {
			loadErr = err
		}
		return ""
	})
	if loadErr != nil {
		return loadErr
	}

	// 5. Transform exports and record live getters.
	var exports []struct{ exp, local string }
	body = reExportDefault.ReplaceAllString(body, "const __esm_default = ")
	if strings.Contains(body, "const __esm_default = ") {
		exports = append(exports, struct{ exp, local string }{"default", "__esm_default"})
	}
	body = reExportVar.ReplaceAllStringFunc(body, func(m string) string {
		sm := reExportVar.FindStringSubmatch(m)
		exports = append(exports, struct{ exp, local string }{sm[2], sm[2]})
		return sm[1] + " " + sm[2]
	})
	body = reExportFunc.ReplaceAllStringFunc(body, func(m string) string {
		sm := reExportFunc.FindStringSubmatch(m)
		exports = append(exports, struct{ exp, local string }{sm[3], sm[3]})
		return sm[1] + "function" + sm[2] + " " + sm[3]
	})
	body = reExportClass.ReplaceAllStringFunc(body, func(m string) string {
		sm := reExportClass.FindStringSubmatch(m)
		exports = append(exports, struct{ exp, local string }{sm[1], sm[1]})
		return "class " + sm[1]
	})
	body = reExportList.ReplaceAllStringFunc(body, func(m string) string {
		sm := reExportList.FindStringSubmatch(m)
		for _, part := range strings.Split(sm[1], ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			localName, expName := part, part
			if fields := strings.Fields(part); len(fields) == 3 && fields[1] == "as" {
				localName, expName = fields[0], fields[2]
			}
			exports = append(exports, struct{ exp, local string }{expName, localName})
		}
		return ""
	})

	// Rewrite references to imported live bindings to `nsVar.export` (outside member access).
	for _, lb := range live {
		reIdent := regexp.MustCompile(`(^|[^.\w$])` + regexp.QuoteMeta(lb.local) + `\b`)
		body = reIdent.ReplaceAllString(body, "${1}"+lb.nsVar+"."+lb.export)
	}

	var wrapped strings.Builder
	wrapped.WriteString("(function(){\n")
	wrapped.WriteString("if (!globalThis.__esmRegistry) Object.defineProperty(globalThis, '__esmRegistry', { value: Object.create(null), writable: true, enumerable: false, configurable: true });\n")
	wrapped.WriteString("const __esm_exports = Object.create(null);\n")
	if modName != "" {
		qName, _ := json.Marshal(modName)
		fmt.Fprintf(&wrapped, "globalThis.__esmRegistry[%s] = __esm_exports;\n", string(qName))
	}
	wrapped.WriteString(depCode.String())
	wrapped.WriteString(body)
	wrapped.WriteString("\n")
	for _, ex := range exports {
		qExp, _ := json.Marshal(ex.exp)
		fmt.Fprintf(&wrapped, "Object.defineProperty(__esm_exports, %s, { get() { return %s; }, enumerable: true, configurable: true });\n", string(qExp), ex.local)
	}
	wrapped.WriteString("})();\n")

	_, err := r.v8iso.Eval(ctx, wrapped.String())
	return err
}
