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
	var ytData []byte
	if data, ok := youtube.ExtractInitialData(body); ok {
		ytData = data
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

	acct := youtubeAccountInfo(ctx, f, ytData)
	return youtube.RenderBrowseHTMLWithAccount(query, videos, acct), true
}

func youtubeAccountInfo(ctx context.Context, f *fetch.Fetcher, ytData []byte) youtube.AccountInfo {
	var acct youtube.AccountInfo
	if len(ytData) > 0 {
		acct = youtube.ParseAccountMenu(ytData)
	}
	sapisid, signedIn := youtubeAuthCookie(f)
	if !signedIn {
		return acct
	}
	acct.SignedIn = true
	if acct.Name != "" || acct.Handle != "" || acct.Email != "" || f == nil {
		return acct
	}
	menuCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	hdr := http.Header{
		"Content-Type":             {"application/json"},
		"Origin":                   {"https://www.youtube.com"},
		"Referer":                  {"https://www.youtube.com/"},
		"X-Goog-AuthUser":          {"0"},
		"X-YouTube-Client-Name":    {"1"},
		"X-YouTube-Client-Version": {"2.20250310.01.00"},
	}
	if sapisid != "" {
		hdr.Set("Authorization", youtube.SAPISIDHash(sapisid, "https://www.youtube.com", time.Now()))
	}
	resp, err := f.Do(menuCtx, fetch.Request{
		Method:          http.MethodPost,
		URL:             "https://www.youtube.com/youtubei/v1/account/account_menu?prettyPrint=false",
		Header:          hdr,
		Body:            youtube.AccountMenuPayload(),
		InitiatorOrigin: "https://www.youtube.com",
		Mode:            "same-origin",
		Dest:            "empty",
	})
	if err == nil && resp != nil && resp.StatusCode == http.StatusOK && len(resp.Body) > 0 {
		fetched := youtube.ParseAccountMenu(resp.Body)
		if fetched.Name != "" {
			acct.Name = fetched.Name
		}
		if fetched.Handle != "" {
			acct.Handle = fetched.Handle
		}
		if fetched.Email != "" {
			acct.Email = fetched.Email
		}
		if fetched.AvatarURL != "" {
			acct.AvatarURL = fetched.AvatarURL
		}
	}
	return acct
}

func youtubeAuthCookie(f *fetch.Fetcher) (sapisid string, signedIn bool) {
	if f == nil || f.Cookies == nil {
		return "", false
	}
	u, err := url.Parse("https://www.youtube.com/")
	if err != nil {
		return "", false
	}
	for _, c := range f.Cookies.Cookies(u) {
		val := strings.TrimSpace(c.Value)
		if val == "" {
			continue
		}
		switch c.Name {
		case "SAPISID", "__Secure-3PAPISID":
			if sapisid == "" {
				sapisid = val
			}
			signedIn = true
		case "SID", "__Secure-3PSID", "LOGIN_INFO":
			signedIn = true
		}
	}
	return sapisid, signedIn
}

func newYouTubeClientFromFetcher(f *fetch.Fetcher) *youtube.Client {
	hc := &http.Client{Timeout: 12 * time.Second}
	if f != nil && f.Dial != nil {
		hc.Transport = &http.Transport{DialContext: f.Dial}
	}
	return youtube.NewClient(hc)
}
