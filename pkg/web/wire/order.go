// Package wire makes requests look on the wire as Chromium's do. Go's
// net/http keeps doing the work: connections, streams, flow control, errors.
// Between it and the connection the headers are put in Chromium's order and
// letters, and HTTP/2's first frames get Chromium's form.
package wire

import (
	"slices"
	"strings"
)

// orders are where each header goes, by kind of request: request.header_order.*
// of the browser's mode. "*" is where headers go that a page made up. A page's
// own requests have their headers in the order of Blink's hash table, so there
// is no reason to look for in it. Without the hints that a server asks for the
// table is smaller, and its order another one ("_hints" is with them).
type orders map[string]map[string]int

func places(s string) map[string]int {
	m := map[string]int{}
	for i, n := range strings.Fields(s) {
		m[n] = i
	}
	return m
}

// field is one header; its name has the letters it was given.
type field struct{ name, value string }

// Redirected marks a request that an answer led to. It is for this package, which
// takes it out: the hints of a page's request come later then.
const Redirected = "Gomium-Redirected"

// Ahead marks one for a page that a speculation rule names, likewise.
const Ahead = "Gomium-Ahead"

// arrange puts the headers of one request in Chromium's order. Headers of the
// same name stay as they are among each other.
func (o orders) arrange(hs []field) []field {
	n := len(hs)
	hs = slices.DeleteFunc(hs, func(h field) bool { return strings.EqualFold(h.name, Redirected) })
	led := len(hs) < n
	n = len(hs)
	hs = slices.DeleteFunc(hs, func(h field) bool { return strings.EqualFold(h.name, Ahead) })
	ahead := len(hs) < n
	has := func(name string) (string, bool) {
		for _, h := range hs {
			if strings.EqualFold(h.name, name) {
				return h.value, true
			}
		}
		return "", false
	}
	_, asked := has("Sec-Ch-Ua-Full-Version-List")
	dest, _ := has("Sec-Fetch-Dest")
	accept, _ := has("Accept")
	_, origin := has("Origin")
	_, asks := has("Access-Control-Request-Method")
	_, page := has("Upgrade-Insecure-Requests")
	_, hints := has("Sec-Ch-Ua")
	purpose, _ := has("Sec-Purpose")
	site, _ := has("Sec-Fetch-Site")
	at := "in_page"
	switch {
	case asks:
		at = "preflight"
	case ahead:
		at = "page_ahead"
		if site == "cross-site" {
			at = "page_ahead_cross"
		}
	case page:
		at = "page"
		if _, there := o["page_redirected"]; led && there {
			at = "page_redirected"
		}
	case !hints && (strings.HasSuffix(dest, "worker") || dest == "empty" && accept == ""): // or the browser itself asks
		at = "worker"
	case origin && dest != "" && (dest != "empty" || purpose == "prefetch"):
		at = "cors"
		if asked {
			at = "cors_hints"
		}
	case asked && accept == "text/event-stream":
		at = "events_hints"
	case asked:
		at = "in_page_hints"
	}
	table := map[string]int{} // the places in Blink's, for those that are in it
	if _, there := o[at]["blink"]; there {
		var names []string
		for _, h := range hs {
			if name := strings.ToLower(h.name); fromBlink(o[at], h, dest, has) && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		slices.SortFunc(names, putFirst)
		for i, name := range blinkOrder(names) {
			table[name] = i
		}
	}
	place := func(h field) int {
		name := strings.ToLower(h.name)
		if i, ok := table[name]; ok {
			return o[at]["blink"]<<16 + i
		}
		if i, ok := o[at][name]; ok {
			return i << 16
		}
		return o[at]["*"] << 16
	}
	slices.SortStableFunc(hs, func(a, b field) int {
		if d := place(a) - place(b); d != 0 {
			return d
		}
		// net/http has the others in another order each time; a browser never does.
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	return hs
}

// fromBlink says whether h is one that Blink puts into its table; the browser and
// the network add the others, which order has.
func fromBlink(order map[string]int, h field, dest string, has func(string) (string, bool)) bool {
	name := strings.ToLower(h.name)
	switch name {
	case "accept": // a script's own
		purpose, _ := has("Sec-Purpose")
		return purpose == "" && (dest == "" || dest == "empty") && h.value != "*/*"
	case "cache-control": // the network's are for the cache modes "no-store" and "no-cache"
		_, both := has("Pragma")
		return !both && h.value != "max-age=0"
	}
	_, there := order[name]
	return !there
}

// ofBlink are the headers that Blink adds to a request after those of the
// script, in this order (FrameFetchContext::AddClientHintsIfNecessary).
var ofBlink = places(`device-memory sec-ch-device-memory rtt downlink ect sec-ch-ua sec-ch-ua-mobile sec-ch-ua-arch sec-ch-ua-platform
	sec-ch-ua-platform-version sec-ch-ua-model sec-ch-ua-full-version sec-ch-ua-full-version-list sec-ch-ua-bitness sec-ch-ua-wow64 sec-ch-ua-form-factors
	save-data sec-ch-prefers-reduced-transparency sec-ch-prefers-reduced-motion dpr sec-ch-dpr viewport-width sec-ch-viewport-width
	sec-ch-viewport-height sec-ch-prefers-color-scheme sec-purpose user-agent`)

// putFirst compares names by when they come into Blink's table. A script's are
// in the order of the alphabet (FetchHeaderList).
func putFirst(a, b string) int {
	i, late := ofBlink[a]
	j, later := ofBlink[b]
	switch {
	case late && later:
		return i - j
	case late:
		return 1
	case later:
		return -1
	}
	return strings.Compare(a, b)
}

// spelled is how Chromium writes a header's name over HTTP/1: hints in small
// letters, the others as Go does.
func spelled(name string) string {
	low := strings.ToLower(name)
	if strings.HasPrefix(low, "sec-ch-") {
		return low
	}
	switch low {
	case "device-memory", "dpr", "viewport-width":
		return low
	}
	return name
}
