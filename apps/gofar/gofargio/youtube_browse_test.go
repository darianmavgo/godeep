package gofargio

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/web/content"
)

func TestIsYouTubeBrowseURL(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"https://www.youtube.com/", true},
		{"https://www.youtube.com", true},
		{"https://youtube.com/", true},
		{"https://m.youtube.com/", true},
		{"https://www.youtube.com/results?search_query=golang", true},
		{"https://m.youtube.com/results?search_query=cats", true},
		{"https://www.youtube.com/feed/trending", true},
		{"https://www.youtube.com/@golang", true},
		{"https://www.youtube.com/channel/UC_x5XG1OV2P6uZZ5FSM9Ttw", true},
		{"https://www.youtube.com/watch?v=jNQXAC9IVRw", false},
		{"https://m.youtube.com/watch?v=jNQXAC9IVRw", false},
		{"https://www.youtube.com/shorts/jNQXAC9IVRw", false},
		{"https://youtu.be/jNQXAC9IVRw", false},
		{"https://www.youtube.com/youtubei/v1/browse", false},
		{"https://example.com/", false},
	}
	for _, tc := range cases {
		if got := isYouTubeBrowseURL(tc.url); got != tc.want {
			t.Errorf("isYouTubeBrowseURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestRenderYouTubeBrowsePageHydratesInitialData(t *testing.T) {
	body := []byte(`<!doctype html><html><body><script>var ytInitialData = {"contents":{"items":[
		{"videoRenderer":{"videoId":"jNQXAC9IVRw","title":{"simpleText":"Video One"},"ownerText":{"simpleText":"Chan 1"},"lengthText":{"simpleText":"1:01"}}},
		{"videoRenderer":{"videoId":"aqz-KE-bpKQ","title":{"simpleText":"Video Two"},"ownerText":{"simpleText":"Chan 2"},"lengthText":{"simpleText":"2:02"}}},
		{"videoRenderer":{"videoId":"dQw4w9WgXcQ","title":{"simpleText":"Video Three"},"ownerText":{"simpleText":"Chan 3"},"lengthText":{"simpleText":"3:03"}}},
		{"videoRenderer":{"videoId":"M7lc1UVf-VE","title":{"simpleText":"Video Four"},"ownerText":{"simpleText":"Chan 4"},"lengthText":{"simpleText":"4:04"}}}
	]}};</script></body></html>`)

	markup, ok := renderYouTubeBrowsePage(context.Background(), "https://www.youtube.com/results?search_query=golang", body, nil)
	if !ok {
		t.Fatal("renderYouTubeBrowsePage returned ok=false for search URL")
	}
	for _, want := range []string{
		`value="golang"`,
		`https://www.youtube.com/watch?v=jNQXAC9IVRw`,
		`https://www.youtube.com/watch?v=M7lc1UVf-VE`,
		`Video One`,
		`Video Four`,
	} {
		if !strings.Contains(markup, want) {
			t.Errorf("hydrated HTML missing %q", want)
		}
	}

	// Verify the hydrated HTML parses and lays out cleanly in GoFar's Blink engine.
	page, err := content.LoadHTMLWithOptions(context.Background(), "https://www.youtube.com/results?search_query=golang", markup, content.Options{
		ViewportWidth:  1200,
		ViewportHeight: 800,
		DarkMode:       true,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	defer page.Close()
	box := page.LayoutBox(1200, nil)
	if box == nil {
		t.Fatal("LayoutBox returned nil")
	}
	_, h := box.Extent()
	if h < 200 {
		t.Fatalf("expected hydrated page height >= 200, got %.1f", h)
	}
}
