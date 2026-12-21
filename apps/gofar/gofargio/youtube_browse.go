package gofargio

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"godeep/pkg/web/fetch"
	"godeep/pkg/youtube"
)

// isYouTubeBrowseURL reports whether rawURL is a YouTube browse/search/channel
// page that should be hydrated from ytInitialData / InnerTube into GoFar's
// fast dark-mode YouTube video grid. Direct video URLs (/watch?v=..., /shorts/...)
// return false because they are handled by GoFar's hardware video player hook.
func isYouTubeBrowseURL(rawURL string) bool {
	if youtube.IsYouTubeVideoURL(rawURL) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "youtube.com", "www.youtube.com", "m.youtube.com":
	default:
		return false
	}
	p := u.Path
	if p == "" || p == "/" {
		return true
	}
	lp := strings.ToLower(p)
	for _, skip := range []string{
		"/youtubei/", "/api/", "/s/", "/yts/", "/iframe_api", "/oembed",
		"/robots.txt", "/favicon.ico", "/account", "/signin", "/servicelogin",
	} {
		if strings.HasPrefix(lp, skip) {
			return false
		}
	}
	if lp == "/results" || strings.HasPrefix(lp, "/results/") ||
		strings.HasPrefix(lp, "/feed/") || lp == "/feed" ||
		strings.HasPrefix(p, "/@") ||
		strings.HasPrefix(lp, "/channel/") ||
		strings.HasPrefix(lp, "/c/") ||
		strings.HasPrefix(lp, "/user/") ||
		lp == "/playlist" ||
		lp == "/gaming" || lp == "/music" || lp == "/podcasts" || lp == "/news" || lp == "/sports" {
		return true
	}
	return false
}

// youtubeBrowseQuery extracts the search_query parameter from a YouTube URL.
func youtubeBrowseQuery(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(u.Query().Get("search_query"))
}

// renderYouTubeBrowsePage extracts real YouTube videos from body's ytInitialData
// (falling back to InnerTube browse/search when YouTube serves an empty
// signed-out shell) and returns the hydrated YouTube Dark Mode HTML page.
func renderYouTubeBrowsePage(ctx context.Context, rawURL string, body []byte, f *fetch.Fetcher) (string, bool) {
	if !isYouTubeBrowseURL(rawURL) {
		return "", false
	}
	query := youtubeBrowseQuery(rawURL)

	var videos []youtube.BrowseVideo
	if data, ok := youtube.ExtractInitialData(body); ok {
		if parsed, err := youtube.ParseBrowseVideos(data, 36); err == nil {
			videos = parsed
		}
	}

	if len(videos) < 4 {
		fbCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		ytc := newYouTubeClientFromFetcher(f)
		var fallback []youtube.BrowseVideo
		var err error
		if query != "" {
			fallback, err = ytc.SearchBrowse(fbCtx, query, 24)
		} else {
			fallback, err = ytc.BrowseHome(fbCtx, 24)
		}
		if err == nil && len(fallback) > len(videos) {
			videos = fallback
		}
	}

	return youtube.RenderBrowseHTMLWithAuth(query, videos, hasYouTubeAuthCookie(f)), true
}

func hasYouTubeAuthCookie(f *fetch.Fetcher) bool {
	if f == nil || f.Cookies == nil {
		return false
	}
	u, err := url.Parse("https://www.youtube.com/")
	if err != nil {
		return false
	}
	for _, c := range f.Cookies.Cookies(u) {
		switch c.Name {
		case "SAPISID", "__Secure-3PAPISID", "SID", "__Secure-3PSID", "LOGIN_INFO":
			if strings.TrimSpace(c.Value) != "" {
				return true
			}
		}
	}
	return false
}

func newYouTubeClientFromFetcher(f *fetch.Fetcher) *youtube.Client {
	hc := &http.Client{Timeout: 12 * time.Second}
	if f != nil && f.Dial != nil {
		hc.Transport = &http.Transport{DialContext: f.Dial}
	}
	return youtube.NewClient(hc)
}
