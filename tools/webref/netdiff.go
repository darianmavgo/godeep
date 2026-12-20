// Package webref implements a pure-Go differential oracle comparing PureGo's
// web engine against real local Chrome/Chromium across network traces, DOM
// layout boxes, and rendered pixels.
package webref

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// NetTrace records an ordered sequence of HTTP hops captured from a browser or
// web engine executing the same navigation or interaction script.
type NetTrace struct {
	Name string   `json:"name,omitempty"`
	Hops []NetHop `json:"hops"`
}

// NetHop captures the observable HTTP, cookie, and Web Storage state for a
// single request/response hop.
type NetHop struct {
	Method          string            `json:"method"`
	URL             string            `json:"url"`
	Status          int               `json:"status"`
	Location        string            `json:"location,omitempty"`
	ContentType     string            `json:"content_type,omitempty"`
	Origin          string            `json:"origin,omitempty"`
	Referer         string            `json:"referer,omitempty"`
	SecFetch        map[string]string `json:"sec_fetch,omitempty"`
	SetCookies      []string          `json:"set_cookies,omitempty"`
	OutboundCookies map[string]string `json:"outbound_cookies,omitempty"`
	SessionStorage  map[string]string `json:"session_storage,omitempty"`
	LocalStorage    map[string]string `json:"local_storage,omitempty"`
}

// NetDelta describes a single divergence between a reference trace and the
// trace under test. HopIndex is 0-based for per-hop diffs and -1 for
// trace-level diffs such as hop_count.
type NetDelta struct {
	HopIndex int    `json:"hop_index"`
	URL      string `json:"url"`
	Field    string `json:"field"`
	RefValue string `json:"ref_value"`
	GotValue string `json:"got_value"`
	Summary  string `json:"summary"`
}

// DiffNet compares ref and got hop-by-hop across HTTP metadata, headers,
// cookies, and post-hop sessionStorage/localStorage keys. It returns nil when
// both traces match.
func DiffNet(ref, got NetTrace) []NetDelta {
	var deltas []NetDelta

	if len(ref.Hops) != len(got.Hops) {
		deltas = append(deltas, NetDelta{
			HopIndex: -1,
			Field:    "hop_count",
			RefValue: strconv.Itoa(len(ref.Hops)),
			GotValue: strconv.Itoa(len(got.Hops)),
			Summary:  fmt.Sprintf("hop count mismatch: ref=%d got=%d", len(ref.Hops), len(got.Hops)),
		})
	}

	n := min(len(ref.Hops), len(got.Hops))
	for i := range n {
		deltas = append(deltas, diffHop(i, ref.Hops[i], got.Hops[i])...)
	}
	return deltas
}

func diffHop(idx int, ref, got NetHop) []NetDelta {
	var deltas []NetDelta

	hopURL := ref.URL
	if hopURL == "" {
		hopURL = got.URL
	}
	method := ref.Method
	if method == "" {
		method = got.Method
	}
	prefix := fmt.Sprintf("Hop %d (%s %s)", idx+1, method, hopURL)

	compareStr := func(field, label, rv, gv string) {
		if rv == gv {
			return
		}
		deltas = append(deltas, NetDelta{
			HopIndex: idx,
			URL:      hopURL,
			Field:    field,
			RefValue: rv,
			GotValue: gv,
			Summary:  fmt.Sprintf("%s: %s ref=%s, got=%s", prefix, label, displayValue(rv, true), displayValue(gv, true)),
		})
	}

	compareStr("method", "Method", ref.Method, got.Method)
	compareStr("url", "URL", ref.URL, got.URL)
	if ref.Status != got.Status {
		rv := strconv.Itoa(ref.Status)
		gv := strconv.Itoa(got.Status)
		deltas = append(deltas, NetDelta{
			HopIndex: idx,
			URL:      hopURL,
			Field:    "status",
			RefValue: rv,
			GotValue: gv,
			Summary:  fmt.Sprintf("%s: Status ref=%s, got=%s", prefix, rv, gv),
		})
	}
	compareStr("location", "Location", ref.Location, got.Location)
	compareStr("content_type", "Content-Type", ref.ContentType, got.ContentType)
	compareStr("origin", "Origin", ref.Origin, got.Origin)
	compareStr("referer", "Referer", ref.Referer, got.Referer)

	deltas = append(deltas, diffMap(idx, hopURL, prefix, "sec_fetch.", "Sec-Fetch-", ref.SecFetch, got.SecFetch, false)...)
	deltas = append(deltas, diffSetCookies(idx, hopURL, prefix, ref.SetCookies, got.SetCookies)...)
	deltas = append(deltas, diffMap(idx, hopURL, prefix, "cookie.", "Cookie", ref.OutboundCookies, got.OutboundCookies, true)...)
	deltas = append(deltas, diffMap(idx, hopURL, prefix, "session_storage.", "sessionStorage", ref.SessionStorage, got.SessionStorage, true)...)
	deltas = append(deltas, diffMap(idx, hopURL, prefix, "local_storage.", "localStorage", ref.LocalStorage, got.LocalStorage, true)...)

	return deltas
}

func diffMap(idx int, hopURL, prefix, fieldPrefix, label string, ref, got map[string]string, bracketKey bool) []NetDelta {
	if len(ref) == 0 && len(got) == 0 {
		return nil
	}
	keys := sortedUnionKeys(ref, got)
	var deltas []NetDelta
	for _, k := range keys {
		rv, rok := ref[k]
		gv, gok := got[k]
		if rok == gok && rv == gv {
			continue
		}
		dispLabel := label + k
		if bracketKey {
			dispLabel = fmt.Sprintf("%s[%q]", label, k)
		}
		deltas = append(deltas, NetDelta{
			HopIndex: idx,
			URL:      hopURL,
			Field:    fieldPrefix + k,
			RefValue: rv,
			GotValue: gv,
			Summary:  fmt.Sprintf("%s: %s ref=%s, got=%s", prefix, dispLabel, displayValue(rv, rok), displayValue(gv, gok)),
		})
	}
	return deltas
}

func diffSetCookies(idx int, hopURL, prefix string, ref, got []string) []NetDelta {
	if len(ref) == 0 && len(got) == 0 {
		return nil
	}
	refByName := groupCookiesByName(ref)
	gotByName := groupCookiesByName(got)
	names := sortedUnionCookieNames(refByName, gotByName)

	var deltas []NetDelta
	for _, name := range names {
		rList := refByName[name]
		gList := gotByName[name]
		slices.Sort(rList)
		slices.Sort(gList)
		m := max(len(rList), len(gList))
		for j := range m {
			var rv, gv string
			var rok, gok bool
			if j < len(rList) {
				rv, rok = rList[j], true
			}
			if j < len(gList) {
				gv, gok = gList[j], true
			}
			if rok == gok && rv == gv {
				continue
			}
			field := "set_cookie." + name
			if m > 1 {
				field = fmt.Sprintf("set_cookie.%s[%d]", name, j)
			}
			deltas = append(deltas, NetDelta{
				HopIndex: idx,
				URL:      hopURL,
				Field:    field,
				RefValue: rv,
				GotValue: gv,
				Summary:  fmt.Sprintf("%s: Set-Cookie[%q] ref=%s, got=%s", prefix, name, displayValue(rv, rok), displayValue(gv, gok)),
			})
		}
	}
	return deltas
}

func groupCookiesByName(raw []string) map[string][]string {
	out := make(map[string][]string, len(raw))
	for _, header := range raw {
		trimmed := strings.TrimSpace(header)
		name := trimmed
		if k, _, ok := strings.Cut(trimmed, "="); ok {
			name = strings.TrimSpace(k)
		}
		out[name] = append(out[name], trimmed)
	}
	return out
}

func sortedUnionKeys(a, b map[string]string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	keys := make([]string, 0, len(a)+len(b))
	for k := range a {
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := seen[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

func sortedUnionCookieNames(a, b map[string][]string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	keys := make([]string, 0, len(a)+len(b))
	for k := range a {
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := seen[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

func displayValue(v string, present bool) string {
	if !present {
		return "<missing>"
	}
	if v == "" {
		return "<empty>"
	}
	return fmt.Sprintf("%q", v)
}
