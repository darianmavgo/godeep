package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	browseEndpoint   = "https://www.youtube.com/youtubei/v1/browse?prettyPrint=false"
	webClientVersion = "2.20250310.01.00"
	webUserAgent     = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/134.0.0.0 Safari/537.36"
)

// BrowseVideo is one YouTube video card extracted from ytInitialData or an
// InnerTube browse/search response.
type BrowseVideo struct {
	ID           string
	Title        string
	Author       string
	Duration     string
	Views        string
	Published    string
	ThumbnailURL string
}

// WatchURL returns the canonical https://www.youtube.com/watch?v=<id> link.
func (v BrowseVideo) WatchURL() string {
	if v.ID == "" {
		return "https://www.youtube.com/"
	}
	return "https://www.youtube.com/watch?v=" + v.ID
}

// DefaultThumbnailURL returns a fast, 16:9 YouTube thumbnail URL for videoID.
func DefaultThumbnailURL(videoID string) string {
	return "https://i.ytimg.com/vi/" + videoID + "/mqdefault.jpg"
}

// ExtractInitialData extracts the embedded ytInitialData JSON payload from
// YouTube HTML (supporting both raw object literals on www.youtube.com and
// JS-escaped string literals on m.youtube.com).
func ExtractInitialData(htmlBody []byte) ([]byte, bool) {
	markers := [][]byte{
		[]byte("var ytInitialData"),
		[]byte(`window["ytInitialData"]`),
		[]byte(`window['ytInitialData']`),
		[]byte("ytInitialData"),
	}
	for _, marker := range markers {
		searchFrom := 0
		for searchFrom < len(htmlBody) {
			idx := bytes.Index(htmlBody[searchFrom:], marker)
			if idx < 0 {
				break
			}
			pos := searchFrom + idx
			searchFrom = pos + len(marker)

			// For the bare "ytInitialData" marker, ensure it is not preceded by
			// an identifier character (e.g. "myytInitialData").
			if len(marker) == len("ytInitialData") && pos > 0 && isJSIdentByte(htmlBody[pos-1]) {
				continue
			}

			i := pos + len(marker)
			for i < len(htmlBody) && isASCIIWhitespace(htmlBody[i]) {
				i++
			}
			if i >= len(htmlBody) || htmlBody[i] != '=' {
				continue
			}
			i++
			for i < len(htmlBody) && isASCIIWhitespace(htmlBody[i]) {
				i++
			}
			if i >= len(htmlBody) {
				continue
			}

			switch htmlBody[i] {
			case '{':
				if end, ok := scanJSONObject(htmlBody, i); ok {
					return htmlBody[i:end], true
				}
			case '\'', '"':
				if decoded, ok := decodeJSStringLiteral(htmlBody, i); ok && len(decoded) > 1 && decoded[0] == '{' {
					return decoded, true
				}
			}
		}
	}
	return nil, false
}

func isJSIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

// scanJSONObject scans from the opening '{' at start and returns the exclusive
// end offset of the matching '}' while respecting JSON string literals.
func scanJSONObject(data []byte, start int) (int, bool) {
	if start >= len(data) || data[start] != '{' {
		return 0, false
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(data); i++ {
		b := data[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
			} else if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}

// decodeJSStringLiteral unescapes a single- or double-quoted JS string literal
// starting at data[start] (used by m.youtube.com for hex-escaped ytInitialData).
func decodeJSStringLiteral(data []byte, start int) ([]byte, bool) {
	if start >= len(data) {
		return nil, false
	}
	quote := data[start]
	if quote != '\'' && quote != '"' {
		return nil, false
	}
	var out bytes.Buffer
	for i := start + 1; i < len(data); i++ {
		b := data[i]
		if b == quote {
			return out.Bytes(), true
		}
		if b != '\\' {
			out.WriteByte(b)
			continue
		}
		i++
		if i >= len(data) {
			return nil, false
		}
		switch data[i] {
		case '\\', '\'', '"', '/':
			out.WriteByte(data[i])
		case 'n':
			out.WriteByte('\n')
		case 'r':
			out.WriteByte('\r')
		case 't':
			out.WriteByte('\t')
		case 'x':
			if i+2 >= len(data) {
				return nil, false
			}
			v, err := strconv.ParseUint(string(data[i+1:i+3]), 16, 8)
			if err != nil {
				return nil, false
			}
			out.WriteByte(byte(v))
			i += 2
		case 'u':
			if i+4 >= len(data) {
				return nil, false
			}
			v, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
			if err != nil {
				return nil, false
			}
			out.WriteRune(rune(v))
			i += 4
		default:
			out.WriteByte(data[i])
		}
	}
	return nil, false
}

// ParseBrowseVideos extracts up to limit unique BrowseVideo items from a
// YouTube ytInitialData or InnerTube browse/search JSON payload.
func ParseBrowseVideos(initialDataJSON []byte, limit int) ([]BrowseVideo, error) {
	if len(bytes.TrimSpace(initialDataJSON)) == 0 {
		return nil, errors.New("youtube: empty initial data JSON")
	}
	if limit <= 0 {
		limit = 36
	}
	var root any
	if err := json.Unmarshal(initialDataJSON, &root); err != nil {
		return nil, fmt.Errorf("youtube: decode initial data: %w", err)
	}
	var out []BrowseVideo
	seen := make(map[string]bool, limit)
	walkBrowseVideos(root, limit, seen, &out)
	return out, nil
}

func walkBrowseVideos(node any, limit int, seen map[string]bool, out *[]BrowseVideo) {
	if len(*out) >= limit {
		return
	}
	switch v := node.(type) {
	case map[string]any:
		// Classic desktop & mobile video renderers.
		for _, key := range []string{
			"videoRenderer",
			"gridVideoRenderer",
			"compactVideoRenderer",
			"videoWithContextRenderer",
			"playlistVideoRenderer",
			"reelItemRenderer",
		} {
			if vr, ok := v[key].(map[string]any); ok {
				if bv, ok := parseClassicVideoRenderer(vr); ok && !seen[bv.ID] {
					seen[bv.ID] = true
					*out = append(*out, bv)
					if len(*out) >= limit {
						return
					}
				}
			}
		}
		// Modern YouTube lockupViewModel (Home, Channels, Recommendations).
		if lv, ok := v["lockupViewModel"].(map[string]any); ok {
			if bv, ok := parseLockupViewModel(lv); ok && !seen[bv.ID] {
				seen[bv.ID] = true
				*out = append(*out, bv)
				if len(*out) >= limit {
					return
				}
			}
		}
		for _, child := range v {
			walkBrowseVideos(child, limit, seen, out)
			if len(*out) >= limit {
				return
			}
		}
	case []any:
		for _, child := range v {
			walkBrowseVideos(child, limit, seen, out)
			if len(*out) >= limit {
				return
			}
		}
	}
}

func parseClassicVideoRenderer(vr map[string]any) (BrowseVideo, bool) {
	id, _ := vr["videoId"].(string)
	if !isVideoID(id) {
		return BrowseVideo{}, false
	}
	title := strings.TrimSpace(firstNonEmpty(
		extractText(vr["title"]),
		extractText(vr["headline"]),
	))
	if title == "" {
		return BrowseVideo{}, false
	}
	author := strings.TrimSpace(firstNonEmpty(
		extractText(vr["ownerText"]),
		extractText(vr["longBylineText"]),
		extractText(vr["shortBylineText"]),
	))
	duration := strings.TrimSpace(extractText(vr["lengthText"]))
	if duration == "" {
		duration = extractOverlayDuration(vr["thumbnailOverlays"])
	}
	views := strings.TrimSpace(firstNonEmpty(
		extractText(vr["shortViewCountText"]),
		extractText(vr["viewCountText"]),
	))
	published := strings.TrimSpace(extractText(vr["publishedTimeText"]))
	thumb := extractThumbnailURL(vr["thumbnail"], id)
	return BrowseVideo{
		ID:           id,
		Title:        title,
		Author:       author,
		Duration:     duration,
		Views:        views,
		Published:    published,
		ThumbnailURL: thumb,
	}, true
}

func parseLockupViewModel(lv map[string]any) (BrowseVideo, bool) {
	id, _ := lv["contentId"].(string)
	if !isVideoID(id) {
		return BrowseVideo{}, false
	}
	if ct, _ := lv["contentType"].(string); ct != "" && ct != "LOCKUP_CONTENT_TYPE_VIDEO" {
		return BrowseVideo{}, false
	}
	meta, _ := lv["metadata"].(map[string]any)
	lmeta, _ := meta["lockupMetadataViewModel"].(map[string]any)
	title := strings.TrimSpace(extractContentString(lmeta["title"]))
	if title == "" {
		return BrowseVideo{}, false
	}

	var author, views, published string
	if cmetaWrap, ok := lmeta["metadata"].(map[string]any); ok {
		if cmeta, ok := cmetaWrap["contentMetadataViewModel"].(map[string]any); ok {
			if rows, ok := cmeta["metadataRows"].([]any); ok {
				for rowIdx, r := range rows {
					rm, _ := r.(map[string]any)
					parts, _ := rm["metadataParts"].([]any)
					for partIdx, p := range parts {
						pm, _ := p.(map[string]any)
						txt := strings.TrimSpace(extractContentString(pm["text"]))
						if txt == "" {
							continue
						}
						if rowIdx == 0 && author == "" {
							author = txt
						} else if rowIdx >= 1 {
							if partIdx == 0 && views == "" {
								views = txt
							} else if published == "" {
								published = txt
							}
						}
					}
				}
			}
		}
	}

	var duration string
	thumb := DefaultThumbnailURL(id)
	if cimg, ok := lv["contentImage"].(map[string]any); ok {
		if tvm, ok := cimg["thumbnailViewModel"].(map[string]any); ok {
			if img, ok := tvm["image"].(map[string]any); ok {
				if u := pickThumbnailSource(img["sources"]); u != "" {
					thumb = u
				}
			}
			if overlays, ok := tvm["overlays"].([]any); ok {
				for _, ov := range overlays {
					om, _ := ov.(map[string]any)
					if ob, ok := om["thumbnailOverlayBadgeViewModel"].(map[string]any); ok {
						if badges, ok := ob["thumbnailBadges"].([]any); ok {
							for _, b := range badges {
								bm, _ := b.(map[string]any)
								if tb, ok := bm["thumbnailBadgeViewModel"].(map[string]any); ok {
									if t, _ := tb["text"].(string); strings.TrimSpace(t) != "" {
										duration = strings.TrimSpace(t)
										break
									}
								}
							}
						}
					}
				}
			}
		}
	}

	return BrowseVideo{
		ID:           id,
		Title:        title,
		Author:       author,
		Duration:     duration,
		Views:        views,
		Published:    published,
		ThumbnailURL: thumb,
	}, true
}

func extractContentString(node any) string {
	m, ok := node.(map[string]any)
	if !ok {
		return ""
	}
	if s, ok := m["content"].(string); ok && s != "" {
		return s
	}
	return extractText(node)
}

func extractOverlayDuration(node any) string {
	arr, ok := node.([]any)
	if !ok {
		return ""
	}
	for _, item := range arr {
		m, _ := item.(map[string]any)
		if tr, ok := m["thumbnailOverlayTimeStatusRenderer"].(map[string]any); ok {
			if t := strings.TrimSpace(extractText(tr["text"])); t != "" {
				return t
			}
		}
	}
	return ""
}

func extractThumbnailURL(thumbNode any, videoID string) string {
	if m, ok := thumbNode.(map[string]any); ok {
		if u := pickThumbnailSource(m["thumbnails"]); u != "" {
			return u
		}
	}
	return DefaultThumbnailURL(videoID)
}

func pickThumbnailSource(arrNode any) string {
	arr, ok := arrNode.([]any)
	if !ok || len(arr) == 0 {
		return ""
	}
	var best string
	var bestWidth float64
	for _, item := range arr {
		m, _ := item.(map[string]any)
		raw, _ := m["url"].(string)
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "//") {
			raw = "https:" + raw
		}
		if !strings.HasPrefix(raw, "https://") && !strings.HasPrefix(raw, "http://") {
			continue
		}
		w, _ := m["width"].(float64)
		// Prefer crisp 320-720px wide thumbnails without downloading huge 1280px+ ones.
		if best == "" || (w >= 300 && w <= 720 && (bestWidth < 300 || bestWidth > 720 || w > bestWidth)) {
			best = raw
			bestWidth = w
		}
	}
	return best
}

func firstNonEmpty(vals ...string) string {
	for _, s := range vals {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// Browse queries YouTube's InnerTube /youtubei/v1/browse endpoint (e.g.
// browseID "FEwhat_to_watch" or "FEtrending") using the WEB client and returns
// up to limit parsed BrowseVideo cards.
func (c *Client) Browse(ctx context.Context, browseID string, limit int) ([]BrowseVideo, error) {
	browseID = strings.TrimSpace(browseID)
	if browseID == "" {
		browseID = "FEwhat_to_watch"
	}
	if limit <= 0 {
		limit = 24
	}
	payload := map[string]any{
		"browseId": browseID,
		"context": map[string]any{
			"client": map[string]any{
				"clientName":    "WEB",
				"clientVersion": webClientVersion,
				"hl":            "en",
				"gl":            "US",
			},
		},
	}
	raw, err := c.postInnerTubeWEB(ctx, browseEndpoint, payload)
	if err != nil {
		return nil, fmt.Errorf("youtube browse(%s): %w", browseID, err)
	}
	videos, err := ParseBrowseVideos(raw, limit)
	if err != nil {
		return nil, err
	}
	return videos, nil
}

// SearchBrowse queries YouTube's InnerTube /youtubei/v1/search endpoint and
// returns full BrowseVideo cards including views, published date, and thumbnails.
func (c *Client) SearchBrowse(ctx context.Context, query string, limit int) ([]BrowseVideo, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("youtube: empty search query")
	}
	if limit <= 0 {
		limit = 24
	}
	payload := map[string]any{
		"query": query,
		"context": map[string]any{
			"client": map[string]any{
				"clientName":    "WEB",
				"clientVersion": webClientVersion,
				"hl":            "en",
				"gl":            "US",
			},
		},
	}
	raw, err := c.postInnerTubeWEB(ctx, searchEndpoint, payload)
	if err != nil {
		return nil, fmt.Errorf("youtube search: %w", err)
	}
	return ParseBrowseVideos(raw, limit)
}

// BrowseHome fetches a rich set of real YouTube videos for the home page,
// trying FEwhat_to_watch, then FEtrending, and finally falling back to an
// InnerTube search query when YouTube serves an empty signed-out home feed.
func (c *Client) BrowseHome(ctx context.Context, limit int) ([]BrowseVideo, error) {
	if limit <= 0 {
		limit = 24
	}
	var best []BrowseVideo
	var lastErr error
	for _, browseID := range []string{"FEwhat_to_watch", "FEtrending"} {
		if ctx.Err() != nil {
			return best, ctx.Err()
		}
		vids, err := c.Browse(ctx, browseID, limit)
		if err != nil {
			lastErr = err
			continue
		}
		if len(vids) > len(best) {
			best = vids
		}
		if len(best) >= 6 {
			return best, nil
		}
	}
	if ctx.Err() != nil {
		return best, ctx.Err()
	}
	vids, err := c.SearchBrowse(ctx, "trending 4k music tech science", limit)
	if err == nil && len(vids) > len(best) {
		return vids, nil
	}
	if len(best) > 0 {
		return best, nil
	}
	if err != nil {
		return nil, err
	}
	return nil, lastErr
}

func (c *Client) postInnerTubeWEB(ctx context.Context, endpoint string, payload map[string]any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", webUserAgent)
	req.Header.Set("X-YouTube-Client-Name", "1")
	req.Header.Set("X-YouTube-Client-Version", webClientVersion)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

var browseChips = []struct {
	Label string
	Query string
}{
	{"Home", ""},
	{"Music", "music"},
	{"Tech", "technology"},
	{"Programming", "golang programming"},
	{"Science", "science documentary"},
	{"Gaming", "gaming"},
	{"4K Nature", "4k nature hdr"},
	{"Live", "live news"},
}

// RenderBrowseHTML renders a fast, crisp YouTube Dark Mode HTML page with a
// working search bar, topic chips, and responsive multi-column video cards.
// Clicking any card navigates to https://www.youtube.com/watch?v=<id>, which
// triggers GoFar's hardware video player hook.
func RenderBrowseHTML(query string, videos []BrowseVideo) string {
	return RenderBrowseHTMLWithAuth(query, videos, false)
}

// RenderBrowseHTMLWithAuth renders the YouTube Dark Mode browse page, showing
// a prominent "Sign in" button in the header when signed out (or a "Signed in"
// badge when Google/YouTube session cookies are present).
func RenderBrowseHTMLWithAuth(query string, videos []BrowseVideo, signedIn bool) string {
	return RenderBrowseHTMLWithAccount(query, videos, AccountInfo{SignedIn: signedIn})
}

// RenderBrowseHTMLWithAccount renders the YouTube Dark Mode browse page with
// the signed-in account name, handle/email, and avatar when available.
func RenderBrowseHTMLWithAccount(query string, videos []BrowseVideo, acct AccountInfo) string {
	q := strings.TrimSpace(query)
	pageTitle := "YouTube"
	heading := "Recommended"
	if q != "" {
		pageTitle = q + " - YouTube"
		heading = fmt.Sprintf(`Search results for "%s"`, html.EscapeString(q))
	}

	var sb strings.Builder
	sb.Grow(4096 + len(videos)*512)
	sb.WriteString(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>`)
	sb.WriteString(html.EscapeString(pageTitle))
	sb.WriteString(`</title>
<style>
  * { box-sizing: border-box; }
  html, body {
    margin: 0;
    padding: 0;
    background: #0f0f0f;
    color: #f1f1f1;
    font-family: sans-serif;
  }
  .yt-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 18px;
    padding: 12px 24px;
    background: #0f0f0f;
    border-bottom: 1px solid #272727;
  }
  .yt-brand {
    display: flex;
    align-items: center;
    gap: 8px;
    text-decoration: none;
    color: #ffffff;
    font-size: 20px;
    font-weight: bold;
    letter-spacing: -0.5px;
    flex-shrink: 0;
  }
  .yt-search {
    display: flex;
    flex: 1;
    max-width: 620px;
    margin: 0 auto;
    gap: 0;
  }
  .yt-input {
    flex: 1;
    height: 38px;
    padding: 0 16px;
    border-radius: 20px 0 0 20px;
    border: 1px solid #303030;
    background: #121212;
    color: #f1f1f1;
    font-size: 14px;
  }
  .yt-btn {
    height: 38px;
    padding: 0 20px;
    border-radius: 0 20px 20px 0;
    border: 1px solid #303030;
    border-left: none;
    background: #222222;
    color: #f1f1f1;
    font-size: 13px;
    font-weight: bold;
  }
  .yt-badge {
    font-size: 11px;
    color: #aaaaaa;
    padding: 4px 10px;
    border-radius: 14px;
    background: #1e1e1e;
    border: 1px solid #303030;
    flex-shrink: 0;
  }
  .yt-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
    padding: 12px 24px;
    background: #0f0f0f;
    border-bottom: 1px solid #1f1f1f;
  }
  .yt-chip {
    display: inline-block;
    padding: 6px 14px;
    border-radius: 8px;
    background: #272727;
    color: #f1f1f1;
    text-decoration: none;
    font-size: 13px;
    font-weight: bold;
  }
  .yt-chip-active {
    background: #f1f1f1;
    color: #0f0f0f;
  }
  .yt-main {
    max-width: 1440px;
    margin: 0 auto;
    padding: 20px 24px 48px 24px;
  }
  .yt-heading-row {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    margin-bottom: 18px;
  }
  .yt-heading {
    margin: 0;
    font-size: 18px;
    font-weight: bold;
    color: #f1f1f1;
  }
  .yt-count {
    font-size: 12px;
    color: #888888;
  }
  .yt-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
    gap: 26px 16px;
  }
  .yt-card {
    display: block;
    text-decoration: none;
    color: #f1f1f1;
  }
  .yt-thumb {
    display: block;
    position: relative;
    aspect-ratio: 16/9;
    border-radius: 12px;
    overflow: hidden;
    background: #1e1e1e;
  }
  .yt-img {
    display: block;
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .yt-dur {
    position: absolute;
    bottom: 6px;
    right: 6px;
    padding: 2px 6px;
    border-radius: 4px;
    background: rgba(0, 0, 0, 0.85);
    color: #ffffff;
    font-size: 11px;
    font-weight: bold;
  }
  .yt-info {
    padding: 10px 2px 0 2px;
  }
  .yt-title {
    font-size: 14px;
    font-weight: bold;
    line-height: 1.35;
    color: #f1f1f1;
    margin: 0 0 5px 0;
  }
  .yt-author {
    font-size: 12px;
    color: #aaaaaa;
    margin: 0 0 2px 0;
  }
  .yt-meta {
    font-size: 12px;
    color: #888888;
    margin: 0;
  }
  .yt-empty {
    padding: 48px 24px;
    text-align: center;
    background: #181818;
    border: 1px solid #272727;
    border-radius: 12px;
    color: #aaaaaa;
    font-size: 14px;
  }
  .yt-actions {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-shrink: 0;
  }
  .yt-signin {
    display: inline-block;
    padding: 8px 16px;
    border-radius: 18px;
    border: 1px solid #3ea6ff;
    color: #3ea6ff;
    text-decoration: none;
    font-size: 13px;
    font-weight: bold;
    white-space: nowrap;
  }
  .yt-signedin {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding: 5px 14px 5px 6px;
    border-radius: 18px;
    border: 1px solid #2e7d32;
    background: #142917;
    color: #81c784;
    text-decoration: none;
    font-size: 13px;
    font-weight: bold;
    white-space: nowrap;
  }
  .yt-avatar {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    object-fit: cover;
    display: block;
  }
</style>
</head>
<body>
  <div class="yt-header">
    <a class="yt-brand" href="https://www.youtube.com/">
      <svg width="32" height="22" viewBox="0 0 32 22">
        <rect x="0" y="0" width="32" height="22" rx="5" fill="#ff0000"/>
        <polygon points="13,6 22,11 13,16" fill="#ffffff"/>
      </svg>
      <span>YouTube</span>
    </a>
    <form class="yt-search" action="https://www.youtube.com/results" method="GET">
      <input class="yt-input" type="text" name="search_query" value="`)
	sb.WriteString(html.EscapeString(q))
	sb.WriteString(`" placeholder="Search YouTube">
      <button class="yt-btn" type="submit">Search</button>
    </form>
    <div class="yt-actions">`)
	if acct.SignedIn {
		sb.WriteString(`<a class="yt-signedin" href="https://www.youtube.com/feed/subscriptions">`)
		if acct.AvatarURL != "" {
			sb.WriteString(`<img class="yt-avatar" src="`)
			sb.WriteString(html.EscapeString(acct.AvatarURL))
			sb.WriteString(`" alt="">`)
		}
		sb.WriteString(`<span>`)
		sb.WriteString(html.EscapeString(acct.DisplayLabel()))
		sb.WriteString(`</span></a>`)
	} else {
		sb.WriteString(`<a class="yt-signin" href="https://accounts.google.com/ServiceLogin?service=youtube&amp;uilel=3&amp;passive=true&amp;continue=https%3A%2F%2Fwww.youtube.com%2Fsignin%3Faction_handle_signin%3Dtrue%26next%3Dhttps%253A%252F%252Fwww.youtube.com%252F">Sign in</a>`)
	}
	sb.WriteString(`
    </div>
  </div>
  <div class="yt-chips">`)

	for _, chip := range browseChips {
		href := "https://www.youtube.com/"
		if chip.Query != "" {
			href = "https://www.youtube.com/results?search_query=" + url.QueryEscape(chip.Query)
		}
		cls := "yt-chip"
		if strings.EqualFold(q, chip.Query) {
			cls = "yt-chip yt-chip-active"
		}
		sb.WriteString(`<a class="`)
		sb.WriteString(cls)
		sb.WriteString(`" href="`)
		sb.WriteString(html.EscapeString(href))
		sb.WriteString(`">`)
		sb.WriteString(html.EscapeString(chip.Label))
		sb.WriteString(`</a>`)
	}

	sb.WriteString(`</div>
  <div class="yt-main">
    <div class="yt-heading-row">
      <h1 class="yt-heading">`)
	sb.WriteString(heading)
	sb.WriteString(`</h1>
      <span class="yt-count">`)
	sb.WriteString(fmt.Sprintf("%d videos", len(videos)))
	sb.WriteString(`</span>
    </div>`)

	if len(videos) == 0 {
		sb.WriteString(`
    <div class="yt-empty">No videos found. Try searching for a topic above.</div>`)
	} else {
		sb.WriteString(`
    <div class="yt-grid">`)
		for _, v := range videos {
			if !isVideoID(v.ID) {
				continue
			}
			watchURL := "https://www.youtube.com/watch?v=" + v.ID
			thumbURL := DefaultThumbnailURL(v.ID)
			if strings.HasPrefix(v.ThumbnailURL, "https://") || strings.HasPrefix(v.ThumbnailURL, "http://") {
				thumbURL = v.ThumbnailURL
			}
			title := v.Title
			if title == "" {
				title = v.ID
			}
			sb.WriteString(`
      <a class="yt-card" href="`)
			sb.WriteString(html.EscapeString(watchURL))
			sb.WriteString(`">
        <div class="yt-thumb">
          <img class="yt-img" src="`)
			sb.WriteString(html.EscapeString(thumbURL))
			sb.WriteString(`" alt="`)
			sb.WriteString(html.EscapeString(title))
			sb.WriteString(`">`)
			if v.Duration != "" {
				sb.WriteString(`<span class="yt-dur">`)
				sb.WriteString(html.EscapeString(v.Duration))
				sb.WriteString(`</span>`)
			}
			sb.WriteString(`
        </div>
        <div class="yt-info">
          <div class="yt-title">`)
			sb.WriteString(html.EscapeString(title))
			sb.WriteString(`</div>`)
			if v.Author != "" {
				sb.WriteString(`
          <div class="yt-author">`)
				sb.WriteString(html.EscapeString(v.Author))
				sb.WriteString(`</div>`)
			}
			metaParts := make([]string, 0, 2)
			if v.Views != "" {
				metaParts = append(metaParts, v.Views)
			}
			if v.Published != "" {
				metaParts = append(metaParts, v.Published)
			}
			if len(metaParts) > 0 {
				sb.WriteString(`
          <div class="yt-meta">`)
				sb.WriteString(html.EscapeString(strings.Join(metaParts, " \u00b7 ")))
				sb.WriteString(`</div>`)
			}
			sb.WriteString(`
        </div>
      </a>`)
		}
		sb.WriteString(`
    </div>`)
	}

	sb.WriteString(`
  </div>
</body>
</html>`)
	return sb.String()
}
