package webref

import (
	"strings"
	"testing"
)

func TestDiffLiveNetworkClassifiesMissingMatchedAndErrors(t *testing.T) {
	chrome := []LiveNetEntry{
		{URL: "https://example.com/", Method: "GET", Kind: "Document", Status: 200, Protocol: "h3", Bytes: 2048, DurationMS: 45},
		{URL: "https://example.com/app.css", Method: "GET", Kind: "Stylesheet", Status: 200, Protocol: "h3", Bytes: 4096, DurationMS: 20, Referer: "https://example.com/"},
		{URL: "https://example.com/font.woff2", Method: "GET", Kind: "Font", Status: 200, Protocol: "h3", Bytes: 18000, DurationMS: 30},
		{URL: "https://example.com/api/data", Method: "GET", Kind: "Fetch", Status: 200, Protocol: "h2", Bytes: 1200, DurationMS: 40, Origin: "https://example.com"},
	}
	godeep := []LiveNetEntry{
		{URL: "https://example.com", Method: "GET", Kind: "document", Status: 200, Bytes: 2048, DurationMS: 60},
		{URL: "https://example.com/app.css", Method: "GET", Kind: "stylesheet", Status: 200, Bytes: 4096, DurationMS: 800, Referer: ""},
		{URL: "https://example.com/api/data", Method: "GET", Kind: "fetch", Status: 403, Bytes: 0, DurationMS: 50, Error: "HTTP 403"},
		{URL: "https://example.com/extra.js", Method: "GET", Kind: "script", Status: 200, Bytes: 300, DurationMS: 10},
	}

	rep := DiffLiveNetwork(chrome, godeep)
	if rep.MatchedCount != 3 {
		t.Fatalf("MatchedCount = %d, want 3", rep.MatchedCount)
	}
	if len(rep.MissingInGoDeep) != 1 || rep.MissingInGoDeep[0].Kind != "font" {
		t.Fatalf("expected 1 missing font, got %+v", rep.MissingInGoDeep)
	}
	if rep.MissingByKind["font"] != 1 {
		t.Fatalf("MissingByKind[font] = %d, want 1", rep.MissingByKind["font"])
	}
	if len(rep.ExtraInGoDeep) != 1 || rep.ExtraInGoDeep[0].URL != "https://example.com/extra.js" {
		t.Fatalf("unexpected ExtraInGoDeep: %+v", rep.ExtraInGoDeep)
	}
	if len(rep.GoDeepErrors) != 1 || rep.GoDeepErrors[0].Status != 403 {
		t.Fatalf("expected 1 GoDeep error (403), got %+v", rep.GoDeepErrors)
	}
	if len(rep.MatchedDiffs) != 2 {
		t.Fatalf("expected 2 matched diffs (app.css referer/slow + api/data 403/origin/empty), got %d: %+v", len(rep.MatchedDiffs), rep.MatchedDiffs)
	}

	md := FormatLiveNetMarkdown("https://example.com", "192.168.4.200:5640", rep)
	if !strings.Contains(md, "Missing in Gomium") || !strings.Contains(md, "font.woff2") || !strings.Contains(md, "status chrome=200 godeep=403") {
		t.Fatalf("unexpected markdown:\n%s", md)
	}
}
