// Package search has the search engines of Chromium 162: which there are,
// which it offers in which country, which one it starts with, and the address
// it searches at. After components/search_engines (template_url.cc,
// template_url_prepopulate_data.cc) and its data, which engines.txt and
// countries.txt are made from.
package search

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "embed"
)

// Engine is what Chromium calls a TemplateURL. In its addresses {searchTerms}
// is where the words go.
type Engine struct {
	Key     string // its name in Chromium's data
	ID      int    // Chromium's prepopulate_id; 0 for one that the person has added
	Name    string
	Keyword string // typed before the words, it searches with this engine
	Search  string
	Suggest string // "" if it has no suggestions
	NewTab  string // the page of a new tab; "" for the browser's own
	Icon    string
}

//go:embed engines.txt
var engineText string

//go:embed countries.txt
var countryText string

type tables struct {
	engines   map[string]Engine
	countries map[string][]string
}

func rows(text string) (list [][]string) {
	for line := range strings.Lines(text) {
		if line = strings.TrimRight(line, "\r\n"); line != "" && line[0] != '#' {
			list = append(list, strings.Split(line, "\t"))
		}
	}
	return list
}

var load = sync.OnceValue(func() tables {
	t := tables{map[string]Engine{}, map[string][]string{}}
	for _, r := range rows(engineText) {
		id, _ := strconv.Atoi(r[1])
		t.engines[r[0]] = Engine{r[0], id, r[2], r[3], r[4], r[5], r[6], r[7]}
	}
	list := rows(countryText)
	for _, r := range list {
		if !strings.HasPrefix(r[1], "=") {
			t.countries[r[0]] = strings.Fields(r[1])
		}
	}
	for _, r := range list {
		if like, ok := strings.CutPrefix(r[1], "="); ok {
			t.countries[r[0]] = t.countries[like]
		}
	}
	return t
})

// ByKey is the engine with that key.
func ByKey(key string) (Engine, bool) {
	e, ok := load().engines[key]
	return e, ok
}

// For is what Chromium offers in a country (an ISO 3166 code), in its order.
// "" and countries it doesn't know have the list for ZZ.
func For(country string) []Engine {
	t := load()
	keys, ok := t.countries[strings.ToUpper(country)]
	if !ok {
		keys = t.countries["ZZ"]
	}
	list := make([]Engine, len(keys))
	for i, k := range keys {
		list[i] = t.engines[k]
	}
	return list
}

// Default is the engine a new profile in a country starts with
// (GetPrepopulatedFallbackSearch): Google, or the first where it isn't offered.
func Default(country string) Engine {
	list := For(country)
	if i := slices.IndexFunc(list, func(e Engine) bool { return e.Key == "google" }); i >= 0 {
		return list[i]
	}
	return list[0]
}

// By says how a search came about; Google's address tells it.
type By struct {
	Page  int           // the kind of page it was typed on
	Took  time.Duration // since the first key; negative if none is known
	Shown []Subtype     // the rows of suggestions
}

// Chromium's metrics::OmniboxEventProto::PageClassification.
const (
	OnBlank   = 2
	OnOther   = 4
	OnNewTab  = 7
	OnResults = 9
	InNewTab  = 15 // the new tab page's own search box
)

// Subtype is a row's omnibox::SuggestSubtype.
type Subtype uint64

const (
	EchoSearch    Subtype = 57
	HistoryURL    Subtype = 60
	HistoryTitle  Subtype = 61
	BookmarkTitle Subtype = 65
)

// URL is the address that searches for words.
func (e Engine) URL(words string, by By) string {
	path, _, _ := strings.Cut(e.Search, "?")
	var b strings.Builder
	for s := e.Search; s != ""; {
		before, rest, found := strings.Cut(s, "{")
		b.WriteString(before)
		if !found {
			break
		}
		var name string
		name, s, _ = strings.Cut(rest, "}")
		switch name {
		case "searchTerms":
			if strings.Contains(path, "{searchTerms}") {
				b.WriteString(url.PathEscape(words))
			} else {
				b.WriteString(escapeQuery(words))
			}
		case "inputEncoding", "outputEncoding":
			b.WriteString("UTF-8")
		case "language":
			b.WriteString("en-US")
		case "yandex:searchPath":
			b.WriteString("search/")
		case "google:baseURL":
			b.WriteString("https://www.google.com/")
		case "google:originalQueryForSuggestion":
			b.WriteString("oq=" + escapeQuery(words) + "&")
		case "google:assistedQueryStats":
			b.WriteString("gs_lcrp=" + base64.RawURLEncoding.EncodeToString(by.stats()) + "&")
		case "google:sourceId":
			b.WriteString("sourceid=chrome&")
		case "google:searchSource":
			switch by.Page {
			case OnNewTab, OnOther, OnResults:
				b.WriteString("source=chrome.ob&")
			case InNewTab:
				b.WriteString("source=chrome.rb&")
			}
		} // the others are empty in a Chromium that has none of Google's own parts
	}
	return b.String()
}

// stats is by as Chromium's ChromeSearchboxStats, for a search with the words as
// they were typed (AutocompleteController::UpdateSearchboxStats).
func (by By) stats() []byte {
	const nativeChrome = 69 // omnibox::TYPE_NATIVE_CHROME
	b := append([]byte{2<<3 | 2, 6}, "chrome"...)
	for i, sub := range append([]Subtype{EchoSearch}, by.Shown...) {
		row := binary.AppendUvarint([]byte{1 << 3}, uint64(i))
		row = binary.AppendUvarint(append(row, 2<<3), nativeChrome)
		row = binary.AppendUvarint(append(row, 3<<3), uint64(sub))
		b = append(append(b, 6<<3|2, byte(len(row))), row...)
	}
	ms := int64(-1)
	if by.Took >= 0 {
		ms = by.Took.Milliseconds()
	}
	how := fmt.Sprintf("%dj0j%d", ms, by.Page)
	b = append(append(binary.AppendUvarint(b, 26<<3|2), byte(len(how))), how...)
	b = append(binary.AppendUvarint(b, 37<<3), 0)    // suggestions shown before anything was typed
	return append(binary.AppendUvarint(b, 38<<3), 0) // whether there could be any
}

// escapeQuery is base::EscapeQueryParamValue, which leaves more as it is than Go.
func escapeQuery(q string) string {
	return strings.NewReplacer("%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*").Replace(url.QueryEscape(q))
}

// Words are what u searches for if it is a page of e's results
// (TemplateURL::ExtractSearchTermsFromURL, for words in the query).
func (e Engine) Words(u *url.URL) string {
	own, err := url.Parse(e.URL("words", By{}))
	if err != nil || !strings.EqualFold(own.Host, u.Host) || strings.TrimSuffix(own.Path, "/") != strings.TrimSuffix(u.Path, "/") {
		return ""
	}
	for k, v := range own.Query() {
		if v[0] == "words" {
			return u.Query().Get(k)
		}
	}
	return ""
}
