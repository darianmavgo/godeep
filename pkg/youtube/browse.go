package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/mode"
)

// webUserAgent is the browser's name, which its pages have too.
func webUserAgent() string { return mode.Chromium().UserAgent() }

const (
	browseEndpoint   = "https://www.youtube.com/youtubei/v1/browse?prettyPrint=false"
	webClientVersion = "2.20250310.01.00"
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
	req.Header.Set("User-Agent", webUserAgent())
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
