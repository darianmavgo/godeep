// Package webref implements a pure-Go differential oracle comparing PureGo's
// web engine against real local Chrome/Chromium across network traces, DOM
// layout boxes, and rendered pixels.
package webref

import (
	"fmt"
	"net/url"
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

// DiffNet compares ref and got across HTTP metadata, headers, cookies, and
// post-hop sessionStorage/localStorage keys. Hop 1 (main document navigation)
// is matched directly; subsequent subresource hops are matched by canonical
// URL (preserving occurrence counts for repeated URLs) so parallel fetches
// arriving in different orders do not produce false-positive shifted diffs.
// Missing and extra URLs are summarized cleanly after matched hop diffs.
// It returns nil when both traces match.
func DiffNet(ref, got NetTrace) []NetDelta {
	if len(ref.Hops) == 0 && len(got.Hops) == 0 {
		return nil
	}

	type indexedHop struct {
		idx int
		hop NetHop
	}

	var matchedDeltas []NetDelta
	var missing []indexedHop
	var extra []indexedHop
	matchedCount := 0

	// Match Hop 1 (main document navigation) directly first.
	refStart := 0
	gotStart := 0
	if len(ref.Hops) > 0 && len(got.Hops) > 0 {
		matchedCount++
		matchedDeltas = append(matchedDeltas, diffHop(0, ref.Hops[0], got.Hops[0])...)
		refStart = 1
		gotStart = 1
	}

	// Index remaining got hops by canonical URL, preserving occurrence order.
	gotQueues := make(map[string][]indexedHop, max(0, len(got.Hops)-gotStart))
	for i := gotStart; i < len(got.Hops); i++ {
		key := canonicalHopURL(got.Hops[i].URL)
		gotQueues[key] = append(gotQueues[key], indexedHop{idx: i, hop: got.Hops[i]})
	}
	gotMatched := make([]bool, len(got.Hops))
	if gotStart == 1 {
		gotMatched[0] = true
	}

	// Match remaining ref hops against got hops by canonical URL.
	for i := refStart; i < len(ref.Hops); i++ {
		rh := ref.Hops[i]
		key := canonicalHopURL(rh.URL)
		q := gotQueues[key]
		if len(q) > 0 {
			gh := q[0]
			gotQueues[key] = q[1:]
			gotMatched[gh.idx] = true
			matchedCount++
			matchedDeltas = append(matchedDeltas, diffHop(i, rh, gh.hop)...)
		} else {
			missing = append(missing, indexedHop{idx: i, hop: rh})
		}
	}

	// Collect unmatched got hops in their original order.
	for i := gotStart; i < len(got.Hops); i++ {
		if !gotMatched[i] {
			extra = append(extra, indexedHop{idx: i, hop: got.Hops[i]})
		}
	}

	var deltas []NetDelta
	if len(ref.Hops) != len(got.Hops) {
		deltas = append(deltas, NetDelta{
			HopIndex: -1,
			Field:    "hop_count",
			RefValue: strconv.Itoa(len(ref.Hops)),
			GotValue: strconv.Itoa(len(got.Hops)),
			Summary: fmt.Sprintf("hop count mismatch: ref=%d got=%d (matched=%d, missing=%d, extra=%d)",
				len(ref.Hops), len(got.Hops), matchedCount, len(missing), len(extra)),
		})
	}

	deltas = append(deltas, matchedDeltas...)

	// Group missing URLs cleanly, preserving first-seen order and counts.
	type urlGroup struct {
		method string
		url    string
		count  int
	}
	groupHops := func(items []indexedHop) []urlGroup {
		if len(items) == 0 {
			return nil
		}
		var groups []urlGroup
		indexByKey := make(map[string]int, len(items))
		for _, it := range items {
			m := it.hop.Method
			if m == "" {
				m = "GET"
			}
			k := m + " " + canonicalHopURL(it.hop.URL)
			if pos, ok := indexByKey[k]; ok {
				groups[pos].count++
			} else {
				indexByKey[k] = len(groups)
				groups = append(groups, urlGroup{method: m, url: it.hop.URL, count: 1})
			}
		}
		return groups
	}

	for _, g := range groupHops(missing) {
		suffix := ""
		if g.count > 1 {
			suffix = fmt.Sprintf(" (x%d)", g.count)
		}
		deltas = append(deltas, NetDelta{
			HopIndex: -1,
			URL:      g.url,
			Field:    "missing_url",
			RefValue: fmt.Sprintf("%s %s", g.method, g.url),
			GotValue: "",
			Summary:  fmt.Sprintf("missing in got: %s %s%s", g.method, g.url, suffix),
		})
	}
	for _, g := range groupHops(extra) {
		suffix := ""
		if g.count > 1 {
			suffix = fmt.Sprintf(" (x%d)", g.count)
		}
		deltas = append(deltas, NetDelta{
			HopIndex: -1,
			URL:      g.url,
			Field:    "extra_url",
			RefValue: "",
			GotValue: fmt.Sprintf("%s %s", g.method, g.url),
			Summary:  fmt.Sprintf("extra in got: %s %s%s", g.method, g.url, suffix),
		})
	}

	return deltas
}

func canonicalHopURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	u, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		u.Fragment = ""
		if u.Path == "" {
			u.Path = "/"
		}
		return u.String()
	}
	return trimmed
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
	if canonicalHopURL(ref.URL) != canonicalHopURL(got.URL) {
		compareStr("url", "URL", ref.URL, got.URL)
	}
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
