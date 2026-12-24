// Package wire makes requests look on the wire as Chromium's do. Go's
// net/http keeps doing the work: connections, streams, flow control, errors.
// Between it and the connection the headers are put in Chromium's order and
// letters, and HTTP/2's first frames get Chromium's form.
package wire

import (
	"slices"
	"strings"
)

// The orders are those of Chromium 159 as tools/modecheck saw them. "*" is
// where headers go that a page made up. A page's own requests have their
// headers in the order of Blink's hash table, so there is no reason to look
// for in it.
var (
	hintsOfPages = "device-memory dpr viewport-width sec-ch-ua sec-ch-ua-mobile sec-ch-ua-full-version sec-ch-ua-arch" +
		" sec-ch-ua-platform sec-ch-ua-platform-version sec-ch-ua-model sec-ch-ua-bitness sec-ch-ua-wow64" +
		" sec-ch-ua-full-version-list sec-ch-ua-form-factors sec-ch-prefers-color-scheme"
	first = "host connection proxy-connection content-length pragma cache-control "
	fetch = " chrome-search-capabilities-version sec-fetch-site sec-fetch-mode sec-fetch-user sec-fetch-dest sec-fetch-storage-access"
	last  = " referer accept-encoding accept-language cookie if-none-match if-modified-since priority"

	ofPage = places(first + hintsOfPages + " upgrade-insecure-requests content-type * user-agent origin accept" + fetch + last)
	// Without the hints that a server asks for, the hash table is smaller, and
	// its order another one.
	inPage     = places(first + "sec-ch-ua-platform content-type * user-agent sec-ch-ua sec-ch-ua-mobile accept origin" + fetch + last)
	inPageFull = places(first + "sec-ch-ua-full-version-list sec-ch-ua-platform viewport-width " + full +
		" content-type * dpr sec-ch-prefers-color-scheme user-agent sec-ch-ua-platform-version accept origin" + fetch + last)
	events = places(first + "sec-ch-ua-full-version-list sec-ch-ua-platform viewport-width " + full +
		" accept content-type * dpr sec-ch-prefers-color-scheme user-agent sec-ch-ua-platform-version origin" + fetch + last)
	// Fonts, modules and what has a crossorigin attribute.
	withCORS     = places(first + "origin sec-ch-ua-platform content-type * user-agent sec-ch-ua sec-ch-ua-mobile accept" + fetch + last)
	withCORSFull = places(first + "origin sec-ch-ua-platform viewport-width sec-ch-ua-full-version-list " + full +
		" content-type * dpr sec-ch-prefers-color-scheme user-agent sec-ch-ua-platform-version accept" + fetch + last)
	ofWorker  = places(first + "accept" + fetch + " referer * user-agent accept-encoding accept-language cookie if-none-match if-modified-since priority")
	preflight = places(first + "accept access-control-request-method access-control-request-headers access-control-request-private-network" +
		" origin user-agent sec-fetch-mode sec-fetch-site sec-fetch-dest * referer accept-encoding accept-language priority")
)

const full = "device-memory sec-ch-ua sec-ch-ua-model sec-ch-ua-mobile sec-ch-ua-form-factors sec-ch-ua-bitness" +
	" sec-ch-ua-wow64 sec-ch-ua-arch sec-ch-ua-full-version"

func places(s string) map[string]int {
	m := map[string]int{}
	for i, n := range strings.Fields(s) {
		m[n] = i
	}
	return m
}

// field is one header; its name has the letters it was given.
type field struct{ name, value string }

// arrange puts the headers of one request in Chromium's order. Headers of the
// same name stay as they are among each other.
func arrange(hs []field) {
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
	at := inPage
	switch {
	case asks:
		at = preflight
	case page:
		at = ofPage
	case !hints && strings.HasSuffix(dest, "worker"):
		at = ofWorker
	case origin && dest != "" && dest != "empty":
		at = withCORS
		if asked {
			at = withCORSFull
		}
	case asked && accept == "text/event-stream":
		at = events
	case asked:
		at = inPageFull
	}
	place := func(h field) int {
		if i, ok := at[strings.ToLower(h.name)]; ok {
			return i
		}
		return at["*"]
	}
	slices.SortStableFunc(hs, func(a, b field) int { return place(a) - place(b) })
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
