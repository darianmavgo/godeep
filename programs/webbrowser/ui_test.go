package webbrowser

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUIHandlerRootAndOpen(t *testing.T) {
	readLocal := func(path string) ([]byte, error) {
		return []byte("<h1>Hi from " + path + "</h1>"), nil
	}
	h := NewHTTPHandler(readLocal, nil)

	// 1. Root serves Web Components Chromium-style GUI.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /: status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, elem := range []string{"<gd-browser>", "gd-tab-strip", "gd-omnibox", "gd-viewport"} {
		if !strings.Contains(body, elem) {
			t.Fatalf("GET / missing %q", elem)
		}
	}

	// 2. /api/open returns parsed JSON document.
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/open?target=demo.html", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /api/open: status %d (%s)", rec2.Code, rec2.Body.String())
	}
	var doc apiDocument
	if err := json.Unmarshal(rec2.Body.Bytes(), &doc); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if doc.Kind != "html" || len(doc.Lines) == 0 || !strings.Contains(doc.Lines[0].Text, "demo.html") {
		t.Fatalf("unexpected apiDocument: %+v", doc)
	}
}
