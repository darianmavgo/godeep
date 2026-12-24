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

// arrange puts the headers of one request in Chromium's order. Headers of the
// same name stay as they are among each other.
func (o orders) arrange(hs []field) []field {
	n := len(hs)
	hs = slices.DeleteFunc(hs, func(h field) bool { return strings.EqualFold(h.name, Redirected) })
	led := len(hs) < n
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
	at := "in_page"
	switch {
	case asks:
		at = "preflight"
	case page:
		at = "page"
		if _, there := o["page_redirected"]; led && there {
			at = "page_redirected"
		}
	case !hints && (strings.HasSuffix(dest, "worker") || dest == "empty" && accept == ""): // or the browser itself asks
		at = "worker"
	case origin && dest != "" && dest != "empty":
		at = "cors"
		if asked {
			at = "cors_hints"
		}
	case asked && accept == "text/event-stream":
		at = "events_hints"
	case asked:
		at = "in_page_hints"
	}
	place := func(h field) int {
		if i, ok := o[at][strings.ToLower(h.name)]; ok {
			return i
		}
		return o[at]["*"]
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
