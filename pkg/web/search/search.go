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
	// Likely is prefetch_likely_navigations: the engine wants searches that are
	// about to be made to be asked for before.
	Likely bool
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
		t.engines[r[0]] = Engine{r[0], id, r[2], r[3], r[4], r[5], r[6], r[7], len(r) > 8 && r[8] == "ALLOWED"}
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
	Page   int           // the kind of page it was typed on
	Took   time.Duration // since the first key; negative if none is known
	Shown  []Row         // the rows of suggestions, without the one for what was typed
	Typed  string        // if a row was chosen: what was typed before
	Chosen int           // that row, counted from 1; 0 for what was typed
	Before bool          // suggestions were asked for before anything was typed
	Ahead  string        // what has the page asked for before it is wanted: AheadSuggested, AheadPressed or ""
}

// Chromium's metrics::OmniboxEventProto::PageClassification.
const (
	OnBlank   = 2
	OnOther   = 4
	OnNewTab  = 7
	OnResults = 9
	InNewTab  = 15 // the new tab page's own search box
)

// kSuggestPrefetchParam and kNavigationPrefetchParam.
const (
	AheadSuggested = "cs"
	AheadPressed   = "op"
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
	return fill(e.Search, words, func(name string) string {
		switch name {
		case "language":
			return "en-US"
		case "yandex:searchPath":
			return "search/"
		case "google:baseURL":
			return "https://www.google.com/"
		case "google:originalQueryForSuggestion":
			if by.Chosen > 0 {
				return "oq=" + escapeQuery(by.Typed) + "&"
			}
			return "oq=" + escapeQuery(words) + "&"
		case "google:assistedQueryStats":
			return "gs_lcrp=" + base64.RawURLEncoding.EncodeToString(by.stats()) + "&"
		case "google:prefetchSource":
			if by.Ahead != "" {
				return "pf=" + by.Ahead + "&"
			}
		case "google:sourceId":
			return "sourceid=chrome&"
		case "google:searchSource":
			switch by.Page {
			case OnNewTab, OnOther, OnResults:
				return "source=chrome.ob&"
			case InNewTab:
				return "source=chrome.rb&"
			}
		}
		return "" // the others are empty in a Chromium that has none of Google's own parts
	})
}

// fill puts words into address where it has {searchTerms}, and what value gives
// for its other names.
func fill(address, words string, value func(name string) string) string {
	path, _, _ := strings.Cut(address, "?")
	var b strings.Builder
	for s := address; s != ""; {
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
		default:
			b.WriteString(value(name))
		}
	}
	return b.String()
}

// stats is by as Chromium's ChromeSearchboxStats, for a search with the words as
// they were typed (AutocompleteController::UpdateSearchboxStats).
func (by By) stats() []byte {
	b := append([]byte{2<<3 | 2, 6}, "chrome"...)
	rows := append([]Row{{Type: TypeNative, Subtypes: []Subtype{EchoSearch}}}, by.Shown...)
	add := func(field byte, i int) {
		row := binary.AppendUvarint([]byte{1 << 3}, uint64(i))
		row = binary.AppendUvarint(append(row, 2<<3), uint64(rows[i].Type))
		for _, sub := range rows[i].Subtypes {
			row = binary.AppendUvarint(append(row, 3<<3), uint64(sub))
		}
		b = append(append(b, field<<3|2, byte(len(row))), row...)
	}
	if by.Chosen > 0 && by.Chosen < len(rows) {
		add(5, by.Chosen)
	}
	for i := range rows {
		add(6, i)
	}
	ms := int64(-1)
	if by.Took >= 0 {
		ms = by.Took.Milliseconds()
	}
	how := fmt.Sprintf("%dj0j%d", ms, by.Page)
	b = append(append(binary.AppendUvarint(b, 26<<3|2), byte(len(how))), how...)
	b = append(binary.AppendUvarint(b, 37<<3), 0) // suggestions shown before anything was typed
	if by.Before {                                // there could have been some
		return append(binary.AppendUvarint(b, 38<<3), 1)
	}
	return append(binary.AppendUvarint(b, 38<<3), 0)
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
	before, _, _ := strings.Cut(e.Search, "={searchTerms}")
	return u.Query().Get(before[strings.LastIndexAny(before, "?&#}")+1:]) // and not that of what was typed (oq)
}

// Same has what of an address says which search it is, with the words in
// one form (TemplateURL::KeepSearchTermsInURL). It is "" for other addresses,
// and for searches of a kind that isn't asked for ahead
// (kDefaultUnsupportedSearchPrefetchModes).
func (e Engine) Same(at string) string {
	u, err := url.Parse(at)
	if err != nil {
		return ""
	}
	words := strings.ToLower(strings.Join(strings.Fields(e.Words(u)), " "))
	q := u.Query()
	if words == "" || q.Get("udm") == "50" || q.Get("imgn") == "1" || q.Get("amc") == "1" {
		return ""
	}
	for _, k := range []string{"cinpts", "aai", "nem", "vsrid", "vsint"} {
		if q.Has(k) {
			return ""
		}
	}
	of := url.Values{"q": {words}}
	for _, k := range []string{"si", "gs_ssp", "udm"} { // search_intent_params
		if q.Has(k) {
			of[k] = q[k]
		}
	}
	return u.Scheme + "://" + u.Host + u.Path + "?" + of.Encode()
}
