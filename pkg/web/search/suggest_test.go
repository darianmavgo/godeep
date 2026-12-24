package search

import (
	"slices"
	"testing"
	"time"
)

// The addresses are those that a plain Chromium 162 asked for, typed into and
// recorded on 2026-12-24.
func TestSuggestURL(t *testing.T) {
	const at, token = "https://www.google.com/complete/s?client=chrome-omni&gs_ri=chrome-ext-ansg&xssi=t&q=", "Ix1x4mzUf_-N2qC8"
	results := "https://www.google.com/search?q=godeep+test&ie=UTF-8"
	for _, c := range []struct {
		ask  Ask
		want string
	}{
		{Ask{Page: AheadNewTab, Token: token}, "&oit=0&oft=1&pgcl=20&gs_rn=42&sugkey=dummytoken"},
		{Ask{Words: "god", Cursor: 3, Page: OnNewTab, Token: token}, "god&oit=1&cp=3&pgcl=7&gs_rn=42&psi=" + token + "&sugkey=dummytoken"},
		{Ask{Words: "godeep ", Cursor: 7, Page: OnNewTab, Token: token}, "godeep+&oit=1&cp=7&pgcl=7&gs_rn=42&psi=" + token + "&sugkey=dummytoken"},
		{Ask{Words: "godeep t", Cursor: 8, Page: OnNewTab, Token: token}, "godeep+t&oit=4&cp=8&pgcl=7&gs_rn=42&psi=" + token + "&sugkey=dummytoken"},
		{Ask{Page: AheadResults, On: results}, "&oit=0&oft=1&url=https%3A%2F%2Fwww.google.com%2Fsearch%3Fq%3Dgodeep%2Btest%26ie%3DUTF-8&pgcl=22&gs_rn=42&sugkey=dummytoken"},
		{Ask{Words: "s", Cursor: 1, Page: OnResults, On: results, Token: token}, "s&oit=1&cp=1&url=https%3A%2F%2Fwww.google.com%2Fsearch%3Fq%3Dgodeep%2Btest%26ie%3DUTF-8&pgcl=9&gs_rn=42&psi=" + token + "&sugkey=dummytoken"},
	} {
		if got := Default("US").SuggestURL(c.ask); got != at+c.want {
			t.Errorf("%+v:\n%s\nwant %s", c.ask, got, at+c.want)
		}
	}
	duck, _ := ByKey("duckduckgo")
	if got := duck.SuggestURL(Ask{Words: "two words"}); got != "https://duckduckgo.com/ac/?q=two+words&type=list" {
		t.Error(got)
	}
	if got := duck.SuggestURL(Ask{}); got != "" {
		t.Errorf("nothing is typed: %s", got)
	}
}

func TestKind(t *testing.T) {
	for words, want := range map[string]int{
		"": 0, " ": 0, "cats": 1, "two words": 4, "?cats": 4, "go.dev": 3, "https://a.test/": 3, "localhost:80": 3, "127.0.0.1": 3,
		"a.b.nosuchtld": 1, "what is a.com": 4, "either/or": 1, "either/or else": 4,
	} {
		if got := kind(words); got != want {
			t.Errorf("%q: %d, want %d", words, got, want)
		}
	}
}

// What an engine mustn't get to know.
func TestPrivate(t *testing.T) {
	for words, want := range map[string]bool{
		"cats": false, "two words": false, "go.dev": false, "go.dev/doc": false, "http://go.dev/doc": false, "https://go.dev": false, "is 3:4 more?": false,
		"c# or go": false, "what is go? a language": false,
		"https://go.dev/doc": true, "ann:secret@go.dev": true, "ann@go.dev/x": true, "https://ann:secret@go.dev": true, "go.dev/?q=1": true, "go.dev:8080": true,
		"file:///C:/mine.txt": true, "C:/mine.txt": true, "javascript:alert(1)": true, "data:text/html,x": true, "go.dev/#part": true, "localhost:80/x": true, "ann:secret": true,
	} {
		if got := private(words); got != want {
			t.Errorf("%q: %v, want %v", words, got, want)
		}
		if got := Default("US").SuggestURL(Ask{Words: words}) == ""; got != want {
			t.Errorf("%q: asked %v", words, !got)
		}
	}
}

func TestRows(t *testing.T) {
	const answer = `)]}'
["ca",["cats","https://cat.test/a","= 4","","  cat   food "],["","Cats at home"],[],{"google:suggesttype":["QUERY","NAVIGATION","CALCULATOR","QUERY","ENTITY"],"google:suggestsubtypes":[[512,433],[44],[],[],[131]]}]`
	want := []Row{
		{Words: "cats", Subtypes: []Subtype{512, 433}},
		{URL: "https://cat.test/a", Title: "Cats at home", Type: 5, Subtypes: []Subtype{44}},
		{Words: "4", Type: 6, Subtypes: []Subtype{}},
		{Words: "cat food", Type: 46, Subtypes: []Subtype{131}},
	}
	got := Rows([]byte(answer), "ca")
	if !slices.EqualFunc(got, want, func(a, b Row) bool {
		return a.Words == b.Words && a.URL == b.URL && a.Title == b.Title && a.Type == b.Type && slices.Equal(a.Subtypes, b.Subtypes)
	}) {
		t.Errorf("%+v\nwant %+v", got, want)
	}
	if got := Rows([]byte(`["ca",["cats"]]`), "ca"); len(got) != 1 || got[0].Words != "cats" {
		t.Errorf("a short answer: %+v", got)
	}
	for _, bad := range []string{"", "<html>", `{"a":1}`, `["dog",["cats"]]`, `["ca"]`, `["ca",7]`, `["ca",[["cats"]]]`, `["ca",["cats"`} {
		if got := Rows([]byte(bad), "ca"); len(got) != 0 {
			t.Errorf("%s: %+v", bad, got)
		}
	}
}

func FuzzRows(f *testing.F) {
	f.Add([]byte(`["ca",["cats","dog"],["x"],[],{"google:suggesttype":["NAVIGATION"],"google:suggestsubtypes":[[1]]}]`))
	f.Fuzz(func(t *testing.T, b []byte) { Rows(b, "ca") })
}

// A row that was chosen is told of before the rows that there were.
func TestChosenRow(t *testing.T) {
	by := By{Page: OnResults, Took: time.Second, Shown: []Row{{Words: "cats", Subtypes: []Subtype{433}}, {Type: TypeNative, Subtypes: []Subtype{HistoryURL}}}, Typed: "ca", Chosen: 1, Before: true}
	want := "\x12\x06chrome*\x07\x08\x01\x10\x00\x18\xb1\x032\x06\x08\x00\x10E\x1892\x07\x08\x01\x10\x00\x18\xb1\x032\x06\x08\x02\x10E\x18<\xd2\x01\x081000j0j9\xa8\x02\x00\xb0\x02\x01"
	if got := string(by.stats()); got != want {
		t.Errorf("%q\nwant %q", got, want)
	}
}
