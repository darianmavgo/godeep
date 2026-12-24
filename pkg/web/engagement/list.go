// Package engagement says which sites may play sound without a click, because
// people play media there: Chromium's media engagement index. It has
// Chromium's list of such sites, for people whose habits aren't known yet, and
// the score of a site from their visits.
package engagement

import (
	_ "embed"
	"encoding/binary"
	"net/url"
	"strings"
	"sync"
)

// preloaded is chrome/browser/resources/media/mei_preload/preloaded_data.pb of
// Chromium: a protocol buffer whose one field is the list.
//
//go:embed preloaded_data.pb
var preloaded []byte

// graph is the list: a graph that spells the hosts, as Chromium's
// net/base/lookup_string_in_fixed_set.cc reads it.
var graph = sync.OnceValue(func() []byte {
	if len(preloaded) == 0 || preloaded[0] != 1<<3|2 {
		return nil
	}
	n, k := binary.Uvarint(preloaded[1:])
	if b := preloaded[1+max(k, 0):]; k > 0 && n <= uint64(len(b)) {
		return b[:n]
	}
	return nil
})

// Listed reports whether the origin of u is on Chromium's list.
func Listed(u *url.URL) bool {
	if u == nil || u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" && port != map[string]string{"http": "80", "https": "443"}[u.Scheme] {
		host += ":" + port
	}
	what, ok := lookup(graph(), host)
	return ok && (what == 1 || u.Scheme == "https" && what == 0)
}

// lookup is the value of s in the graph g.
func lookup(g []byte, s string) (value int, ok bool) {
	defer func() {
		if recover() != nil { // g is cut off
			value, ok = 0, false
		}
	}()
	at, label := 0, false // in the middle of a label
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 {
			return 0, false
		}
		if label {
			if g[at]&0x7f != c {
				return 0, false
			}
		} else if at, ok = child(g, at, func(b byte) bool { return b&0x7f == c }); !ok {
			return 0, false
		}
		label = g[at]&0x80 == 0
		at++
	}
	if !label {
		if at, ok = child(g, at, func(b byte) bool { return b&0xe0 == 0x80 }); !ok {
			return 0, false
		}
	}
	if g[at]&0xe0 != 0x80 {
		return 0, false
	}
	return int(g[at] & 0x1f), true
}

// child finds the node after the offsets at at whose first byte is wanted.
func child(g []byte, at int, wanted func(byte) bool) (int, bool) {
	for node := at; ; {
		b := g[at]
		switch b & 0x60 {
		case 0x60:
			node += int(b&0x1f)<<16 | int(g[at+1])<<8 | int(g[at+2])
			at += 3
		case 0x40:
			node += int(b&0x1f)<<8 | int(g[at+1])
			at += 2
		default:
			node += int(b & 0x3f)
			at++
		}
		if wanted(g[node]) {
			return node, true
		}
		if b&0x80 != 0 {
			return 0, false
		}
	}
}
