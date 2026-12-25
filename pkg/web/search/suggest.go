package search

import (
	"encoding/json"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// Ask is a question for suggestions, as Chromium's address bar asks it.
type Ask struct {
	Words  string // as typed; "" asks for what goes before anything is typed
	Cursor int    // characters before it
	Page   int    // the kind of page it's typed on
	On     string // that page's address, where it is one of the engine's results
	Token  string // the same while somebody types
}

// The kinds of page of a question that is asked ahead, before the address bar
// has the focus.
const (
	AheadNewTab  = 20 // NTP_ZPS_PREFETCH
	AheadResults = 22 // SRP_ZPS_PREFETCH
)

// Before reports whether e has suggestions for when nothing is typed yet: its
// address then has a place for that.
func (e Engine) Before() bool { return strings.Contains(e.Suggest, "{google:omniboxFocusType}") }

// SuggestURL is the address that a is asked at; "" if e has no suggestions, or
// if a is something that an engine shouldn't get to know
// (SearchProvider::IsQueryPotentiallyPrivate).
func (e Engine) SuggestURL(a Ask) string {
	if e.Suggest == "" || e.Suggest == e.Search || a.Words == "" && !e.Before() || a.Words != "" && private(a.Words) {
		return ""
	}
	return fill(e.Suggest, a.Words, func(name string) string {
		switch name {
		case "google:baseSuggestURL":
			return "https://www.google.com/complete/"
		case "google:suggestPath":
			return "s"
		case "google:suggestClient":
			return "chrome-omni"
		case "google:suggestRid":
			return "chrome-ext-ansg"
		case "google:inputType":
			return "oit=" + strconv.Itoa(kind(a.Words)) + "&"
		case "google:omniboxFocusType":
			if a.Words == "" {
				return "oft=1&"
			}
		case "google:cursorPosition":
			if a.Words != "" {
				return "cp=" + strconv.Itoa(a.Cursor) + "&"
			}
		case "google:currentPageUrl":
			if a.On != "" {
				return "url=" + escapeQuery(a.On) + "&"
			}
		case "google:pageClassification":
			return "pgcl=" + strconv.Itoa(a.Page) + "&"
		case "google:searchVersion":
			return "gs_rn=42&"
		case "google:sessionToken":
			if a.Words != "" && a.Token != "" {
				return "psi=" + a.Token + "&"
			}
		case "google:suggestAPIKeyParameter":
			return "dummytoken" // what a Chromium without Google's keys has
		}
		return ""
	})
}

// Chromium's metrics::OmniboxInputType.
const (
	isEmpty   = 0
	isUnknown = 1
	isURL     = 3
	isQuery   = 4
)

// kind is what words look like (AutocompleteInput::Parse, without its rarer
// cases).
func kind(words string) int {
	s := strings.TrimSpace(words)
	if s == "" {
		return isEmpty
	}
	if s[0] == '?' {
		return isQuery
	}
	scheme, rest, has := strings.Cut(s, "://")
	if has && !strings.ContainsAny(scheme, " \t") {
		return isURL
	}
	rest = s
	host, _, path := strings.Cut(rest, "/")
	if strings.ContainsAny(host, " \t") {
		return isQuery
	}
	host = host[strings.LastIndexByte(host, '@')+1:]
	host, _, _ = strings.Cut(host, ":")
	if _, err := netip.ParseAddr(host); err == nil || strings.EqualFold(host, "localhost") {
		return isURL
	}
	if dot := strings.LastIndexByte(host, '.'); dot > 0 {
		if _, icann := publicsuffix.PublicSuffix(strings.ToLower(host)); icann {
			return isURL
		}
	}
	if path && strings.ContainsAny(rest, " \t") {
		return isQuery
	}
	return isUnknown
}

// private: other schemes than the web's, whose text may be a user's name and
// password as well; names, ports and questions in addresses; and what of a
// secure site is asked for.
func private(words string) bool {
	s, k := strings.TrimSpace(words), kind(words)
	scheme, rest, has := strings.Cut(s, ":")
	if !has || strings.ContainsAny(scheme, " \t./?#@") {
		scheme, rest = "http", s
	} else if l := strings.ToLower(scheme); l != "http" && l != "https" && l != "ftp" {
		return k != isQuery
	}
	rest = strings.TrimPrefix(rest, "//")
	rest, ref, _ := strings.Cut(rest, "#")
	rest, query, _ := strings.Cut(rest, "?")
	host, _, slash := strings.Cut(rest, "/")
	if k == isQuery && strings.ContainsAny(host, " \t") {
		return strings.Contains(s, "://") // words with a part of an address in them
	}
	_, port, _ := strings.Cut(host[strings.LastIndexByte(host, ']')+1:], ":")
	return strings.Contains(host, "@") || port != "" || query != "" || ref != "" && k == isURL ||
		strings.EqualFold(scheme, "https") && slash
}

// Row is a suggestion.
type Row struct {
	Words    string // to search for; "" if it is a page
	URL      string
	Title    string
	Type     int // omnibox::SuggestType
	Subtypes []Subtype
	// The engine takes it for likely that this row is chosen: Ahead wants its page
	// asked for before, Build that page made as well.
	Ahead, Build bool
}

// The types that rows have; the others aren't told apart.
const (
	TypeQuery  = 0
	TypeNative = 69 // from the browser itself
)

var suggestTypes = map[string]int{
	"CALCULATOR": 6, "ENTITY": 46, "TAIL": 33, "PERSONALIZED_QUERY": 35, "PROFILE": 44, "NAVIGATION": 5,
	"PERSONALIZED_NAVIGATION": 83, "CHROME_QUERY_TILES": 171, "CATEGORICAL_QUERY": 185, "FUSEBOX_ACTION": 203,
}

// Rows reads an engine's answer about words
// (SearchSuggestionParser::ParseSuggestResults).
func Rows(answer []byte, words string) (list []Row) {
	text := string(answer)
	if i := strings.IndexAny(text, "[{"); i >= 0 {
		text = text[i:] // before it is what keeps scripts from running it
	}
	var parts []json.RawMessage
	var of string
	var says []json.RawMessage
	if json.Unmarshal([]byte(text), &parts) != nil || len(parts) < 2 ||
		json.Unmarshal(parts[0], &of) != nil || of != words || json.Unmarshal(parts[1], &says) != nil {
		return nil
	}
	var titles []string
	if len(parts) > 2 {
		_ = json.Unmarshal(parts[2], &titles)
	}
	var more struct {
		Types    []string    `json:"google:suggesttype"`
		Subtypes [][]Subtype `json:"google:suggestsubtypes"`
		Client   struct {
			Prefetch  *int `json:"phi"`
			Prerender *int `json:"pre"`
		} `json:"google:clientdata"`
	}
	if len(parts) > 4 {
		_ = json.Unmarshal(parts[4], &more)
	}
	for i, raw := range says {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			break
		}
		if s = strings.Join(strings.Fields(s), " "); s == "" {
			continue
		}
		is := func(at *int) bool { return at != nil && *at == i }
		r := Row{Words: s, Ahead: is(more.Client.Prefetch), Build: is(more.Client.Prerender)}
		if i < len(more.Types) {
			r.Type = suggestTypes[more.Types[i]]
		}
		if i < len(more.Subtypes) {
			r.Subtypes = more.Subtypes[i]
		}
		switch r.Type {
		case 5, 83:
			if !strings.Contains(s, "://") {
				s = "http://" + s
			}
			u, err := url.Parse(s)
			if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
				continue
			}
			r.Words, r.URL = "", u.String()
			if i < len(titles) {
				r.Title = titles[i]
			}
		case 6:
			if r.Words = strings.TrimSpace(strings.TrimPrefix(s, "= ")); r.Words == "" {
				continue
			}
		}
		list = append(list, r)
	}
	return list
}
