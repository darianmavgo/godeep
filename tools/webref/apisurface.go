package webref

import (
	"encoding/json"
	"sort"
	"strings"
)

// API-surface diff: the same probe runs in Gomium and Chromium on the same
// page and lists, for the interfaces bot checks read (window, navigator,
// document, screen, canvas, WebGL, audio, ...), every property and its
// typeof. What Chromium has and Gomium lacks is a JS signal a fingerprinting
// script (Google's BotGuard) can see, and what it calls and Gomium lacks
// throws "not a function" into the bgRequest token.

// apiSurfaceJS walks own and inherited property names of each root.
const apiSurfaceJS = `(() => {
  const roots = {
    window: globalThis,
    navigator: navigator,
    document: document,
    screen: screen,
    history: history,
    location: location,
    performance: performance,
    "navigator.userAgentData": navigator.userAgentData,
    "navigator.mediaDevices": navigator.mediaDevices,
    "navigator.storage": navigator.storage,
    "navigator.permissions": navigator.permissions,
    "navigator.credentials": navigator.credentials,
    "document.documentElement": document.documentElement,
    "document.body": document.body,
    "HTMLElement.prototype": typeof HTMLElement === "function" ? HTMLElement.prototype : undefined,
    "HTMLInputElement.prototype": typeof HTMLInputElement === "function" ? HTMLInputElement.prototype : undefined,
    "HTMLCanvasElement.prototype": typeof HTMLCanvasElement === "function" ? HTMLCanvasElement.prototype : undefined,
    "HTMLIFrameElement.prototype": typeof HTMLIFrameElement === "function" ? HTMLIFrameElement.prototype : undefined,
    "CanvasRenderingContext2D.prototype": typeof CanvasRenderingContext2D === "function" ? CanvasRenderingContext2D.prototype : undefined,
    "WebGLRenderingContext.prototype": typeof WebGLRenderingContext === "function" ? WebGLRenderingContext.prototype : undefined,
    "AudioContext.prototype": typeof AudioContext === "function" ? AudioContext.prototype : undefined,
    "OfflineAudioContext.prototype": typeof OfflineAudioContext === "function" ? OfflineAudioContext.prototype : undefined,
    "Element.prototype": typeof Element === "function" ? Element.prototype : undefined,
    "Node.prototype": typeof Node === "function" ? Node.prototype : undefined,
    "Event.prototype": typeof Event === "function" ? Event.prototype : undefined,
    "Function.prototype": Function.prototype,
    "Object": Object,
    "Math": Math,
    "Intl": typeof Intl === "object" ? Intl : undefined,
    "crypto.subtle": typeof crypto === "object" ? crypto.subtle : undefined,
  };
  const out = {};
  for (const [name, obj] of Object.entries(roots)) {
    const props = {};
    if (obj === undefined || obj === null) { out[name] = null; continue; }
    const seen = new Set();
    for (let o = obj; o && o !== Object.prototype; o = Object.getPrototypeOf(o)) {
      let names = [];
      try { names = Object.getOwnPropertyNames(o); } catch (e) {}
      for (const k of names) {
        if (seen.has(k) || /^(__|_)/.test(k) || /^\d+$/.test(k)) continue;
        seen.add(k);
        let t;
        try { const v = obj[k]; t = v === null ? "null" : typeof v; } catch (e) { t = "throws"; }
        props[k] = t;
      }
    }
    out[name] = props;
  }
  return JSON.stringify(out);
})()`

// APISurface maps root name -> property -> typeof (nil root: absent).
type APISurface map[string]map[string]string

// ParseAPISurface decodes apiSurfaceJS's JSON result.
func ParseAPISurface(s string) (APISurface, error) {
	var out APISurface
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// APIGap is one property Chromium has that Gomium lacks or types differently.
type APIGap struct {
	Path     string `json:"path"`
	Chromium string `json:"chromium"`
	Gomium   string `json:"gomium"`
}

// ignoredAPI are properties whose absence or type says nothing: Gomium's own
// event handler slots and page-script globals differ by page state, and
// Chromium-only debugging hooks.
func ignoredAPI(root, prop string) bool {
	if root == "window" {
		// Page globals (minified names, JSONP callbacks, Closure state).
		if len(prop) <= 3 || strings.ContainsAny(prop, "$_") || strings.HasPrefix(prop, "WIZ") || strings.HasPrefix(prop, "IJ_") {
			return true
		}
	}
	return false
}

// DiffAPISurface lists what Gomium lacks: roots Chromium has and Gomium does
// not, and properties that are functions or objects in Chromium but
// undefined (or a different type) in Gomium. Sorted by path.
func DiffAPISurface(chromium, gomium APISurface) []APIGap {
	var out []APIGap
	for root, cprops := range chromium {
		gprops, ok := gomium[root]
		if cprops == nil {
			continue
		}
		if !ok || gprops == nil {
			out = append(out, APIGap{Path: root, Chromium: "object", Gomium: "undefined"})
			continue
		}
		for prop, ct := range cprops {
			if ignoredAPI(root, prop) {
				continue
			}
			gt, has := gprops[prop]
			if !has {
				gt = "undefined"
			}
			if ct == gt || ct == "undefined" {
				continue
			}
			// A value Gomium has with a different primitive type matters less
			// than a missing function or object; keep both, functions first.
			out = append(out, APIGap{Path: root + "." + prop, Chromium: ct, Gomium: gt})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		fi, fj := out[i].Chromium == "function", out[j].Chromium == "function"
		if fi != fj {
			return fi
		}
		return out[i].Path < out[j].Path
	})
	return out
}
