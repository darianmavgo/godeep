// Package youtube resolves and downloads YouTube videos using YouTube's
// InnerTube API in pure Go, producing standard fast-start H.264 + AAC MP4
// files ready for godeep's hardware AVD video player.
package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/mp4"
)

const (
	playerEndpoint  = "https://www.youtube.com/youtubei/v1/player?prettyPrint=false"
	searchEndpoint  = "https://www.youtube.com/youtubei/v1/search?prettyPrint=false"
	visitorEndpoint = "https://www.youtube.com/youtubei/v1/visitor_id?prettyPrint=false"

	// SampleMP4URL is a public-domain CC0 H.264+AAC MP4 used when the user
	// explicitly asks for `youtube --sample`.
	SampleMP4URL   = "https://interactive-examples.mdn.mozilla.net/media/cc0-videos/flower.mp4"
	SampleMP4Title = "Blooming Flower (MDN CC0 H.264+AAC)"

	// downloadChunkSize is the byte range per request when fetching DASH
	// streams from googlevideo.com so YouTube does not throttle the transfer.
	downloadChunkSize = 2 << 20 // 2 MiB
)

// Client talks to YouTube's InnerTube API and googlevideo CDN.
type Client struct {
	HTTP *http.Client
}

// NewClient returns a Client using hc (or http.DefaultClient when nil).
func NewClient(hc *http.Client) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{HTTP: hc}
}

// Stream is one downloadable media stream from InnerTube.
type Stream struct {
	Itag          int
	URL           string
	MimeType      string
	Width         int
	Height        int
	FPS           int
	Bitrate       int
	ContentLength int64
	QualityLabel  string
}

// Video is a resolved YouTube video with its best H.264 + AAC streams.
type Video struct {
	ID         string
	Title      string
	Author     string
	Duration   time.Duration
	ClientName string
	UserAgent  string

	// Muxed is set when InnerTube returned a progressive video+audio MP4.
	Muxed *Stream
	// Video and Audio are adaptive H.264 and AAC-LC streams (DASH fMP4).
	Video *Stream
	Audio *Stream
}

// PrimaryVideo returns the video stream that will be played (adaptive Video
// if available, otherwise Muxed).
func (v *Video) PrimaryVideo() *Stream {
	if v.Video != nil {
		return v.Video
	}
	return v.Muxed
}

// TotalBytes returns the estimated total download size in bytes.
func (v *Video) TotalBytes() int64 {
	if v.Video != nil {
		n := v.Video.ContentLength
		if v.Audio != nil {
			n += v.Audio.ContentLength
		}
		return n
	}
	if v.Muxed != nil {
		return v.Muxed.ContentLength
	}
	return 0
}

// SearchResult is one video returned by YouTube search.
type SearchResult struct {
	ID       string
	Title    string
	Author   string
	Duration string
}

// ParseVideoID extracts an 11-character YouTube video ID from a URL
// (youtube.com/watch?v=..., youtu.be/..., youtube.com/shorts/..., /embed/...,
// /live/...) or accepts a raw 11-character video ID directly.
func ParseVideoID(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	if isVideoID(s) {
		return s, true
	}
	return parseVideoIDFromURL(s)
}

// IsYouTubeVideoURL reports whether raw is a YouTube URL pointing to a video
// (not a bare 11-character string and not a YouTube homepage/search page).
func IsYouTubeVideoURL(raw string) bool {
	_, ok := parseVideoIDFromURL(strings.TrimSpace(raw))
	return ok
}

func parseVideoIDFromURL(s string) (string, bool) {
	if !strings.Contains(s, "://") {
		if strings.HasPrefix(s, "youtube.com/") || strings.HasPrefix(s, "www.youtube.com/") ||
			strings.HasPrefix(s, "m.youtube.com/") || strings.HasPrefix(s, "music.youtube.com/") ||
			strings.HasPrefix(s, "youtu.be/") {
			s = "https://" + s
		} else {
			return "", false
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "youtu.be":
		id := strings.Trim(u.Path, "/")
		if i := strings.IndexByte(id, '/'); i >= 0 {
			id = id[:i]
		}
		return id, isVideoID(id)
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com", "youtube-nocookie.com", "www.youtube-nocookie.com":
		if u.Path == "/watch" || strings.HasPrefix(u.Path, "/watch/") {
			id := u.Query().Get("v")
			return id, isVideoID(id)
		}
		for _, prefix := range []string{"/shorts/", "/embed/", "/live/", "/v/"} {
			if rest, ok := strings.CutPrefix(u.Path, prefix); ok {
				if i := strings.IndexByte(rest, '/'); i >= 0 {
					rest = rest[:i]
				}
				return rest, isVideoID(rest)
			}
		}
	}
	return "", false
}

func isVideoID(s string) bool {
	if len(s) != 11 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

type innertubeClient struct {
	Name             string
	ID               string
	Version          string
	UserAgent        string
	NeedsVisitorData bool
	ClientBody       map[string]any
}

// playerClients lists InnerTube clients in preference order.
// IOS_PRODUCER and VISIONOS are tried first because they return direct H.264
// (avc1) and AAC (mp4a) adaptive streams without enforcing the ~12-14 MiB GVS
// PO-token HTTP 403 cutoff that ANDROID and IOS hit on long HD videos.
var playerClients = []innertubeClient{
	{
		Name:      "IOS_PRODUCER",
		ID:        "92",
		Version:   "0.147.945",
		UserAgent: "com.google.ios.youtubeproducer/0.147.945 (iPhone16,2; U; CPU iOS 18_3_2 like Mac OS X;)",
		ClientBody: map[string]any{
			"clientName":    "IOS_PRODUCER",
			"clientVersion": "0.147.945",
			"deviceMake":    "Apple",
			"deviceModel":   "iPhone16,2",
			"userAgent":     "com.google.ios.youtubeproducer/0.147.945 (iPhone16,2; U; CPU iOS 18_3_2 like Mac OS X;)",
			"osName":        "iPhone",
			"osVersion":     "18.3.2.22D82",
			"hl":            "en",
			"gl":            "US",
		},
	},
	{
		Name:             "VISIONOS",
		ID:               "101",
		Version:          "1.02",
		UserAgent:        "Mozilla/5.0 (Macintosh; Intel Mac OS X 15_7_3) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15",
		NeedsVisitorData: true,
		ClientBody: map[string]any{
			"clientName":    "VISIONOS",
			"clientVersion": "1.02",
			"deviceMake":    "Apple",
			"deviceModel":   "RealityDevice17,1",
			"userAgent":     "Mozilla/5.0 (Macintosh; Intel Mac OS X 15_7_3) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15",
			"osName":        "visionOS",
			"osVersion":     "26.5.23O471",
			"hl":            "en",
			"gl":            "US",
		},
	},
	{
		Name:      "ANDROID",
		ID:        "3",
		Version:   "21.26.364",
		UserAgent: "com.google.android.youtube/21.26.364 (Linux; U; Android 11) gzip",
		ClientBody: map[string]any{
			"clientName":        "ANDROID",
			"clientVersion":     "21.26.364",
			"androidSdkVersion": 30,
			"userAgent":         "com.google.android.youtube/21.26.364 (Linux; U; Android 11) gzip",
			"osName":            "Android",
			"osVersion":         "11",
			"hl":                "en",
			"gl":                "US",
		},
	},
	{
		Name:      "IOS",
		ID:        "5",
		Version:   "21.26.4",
		UserAgent: "com.google.ios.youtube/21.26.4 (iPhone16,2; U; CPU iOS 18_3_2 like Mac OS X;)",
		ClientBody: map[string]any{
			"clientName":    "IOS",
			"clientVersion": "21.26.4",
			"deviceMake":    "Apple",
			"deviceModel":   "iPhone16,2",
			"userAgent":     "com.google.ios.youtube/21.26.4 (iPhone16,2; U; CPU iOS 18_3_2 like Mac OS X;)",
			"osName":        "iPhone",
			"osVersion":     "18.3.2.22D82",
			"hl":            "en",
			"gl":            "US",
		},
	},
}

type playerResponse struct {
	PlayabilityStatus struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	} `json:"playabilityStatus"`
	VideoDetails struct {
		VideoID       string `json:"videoId"`
		Title         string `json:"title"`
		Author        string `json:"author"`
		LengthSeconds string `json:"lengthSeconds"`
	} `json:"videoDetails"`
	StreamingData struct {
		Formats         []rawFormat `json:"formats"`
		AdaptiveFormats []rawFormat `json:"adaptiveFormats"`
	} `json:"streamingData"`
}

type rawFormat struct {
	Itag          int    `json:"itag"`
	URL           string `json:"url"`
	MimeType      string `json:"mimeType"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	FPS           int    `json:"fps"`
	Bitrate       int    `json:"bitrate"`
	ContentLength string `json:"contentLength"`
	QualityLabel  string `json:"qualityLabel"`
}

func (f rawFormat) toStream() *Stream {
	n, _ := strconv.ParseInt(f.ContentLength, 10, 64)
	return &Stream{
		Itag:          f.Itag,
		URL:           f.URL,
		MimeType:      f.MimeType,
		Width:         f.Width,
		Height:        f.Height,
		FPS:           f.FPS,
		Bitrate:       f.Bitrate,
		ContentLength: n,
		QualityLabel:  f.QualityLabel,
	}
}

// Resolve queries YouTube's InnerTube /youtubei/v1/player endpoint for videoID
// and selects the best H.264 (avc1) video stream up to maxHeight (default 1080)
// and best AAC-LC (mp4a) audio stream.
func (c *Client) Resolve(ctx context.Context, videoID string, maxHeight int) (*Video, error) {
	if !isVideoID(videoID) {
		return nil, fmt.Errorf("youtube: invalid video ID %q", videoID)
	}
	if maxHeight <= 0 {
		maxHeight = 1080
	}
	var lastErr error
	for _, ic := range playerClients {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		v, err := c.resolveWithClient(ctx, videoID, maxHeight, ic)
		if err == nil {
			return v, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("youtube: no playable streams found")
	}
	return nil, lastErr
}

func (c *Client) fetchVisitorData(ctx context.Context, ic innertubeClient) string {
	payload := map[string]any{
		"context": map[string]any{
			"client": map[string]any{
				"clientName":    ic.Name,
				"clientVersion": ic.Version,
				"hl":            "en",
				"gl":            "US",
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, visitorEndpoint, bytes.NewReader(body))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ic.UserAgent)
	req.Header.Set("X-YouTube-Client-Name", ic.ID)
	req.Header.Set("X-YouTube-Client-Version", ic.Version)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return ""
	}
	var out struct {
		ResponseContext struct {
			VisitorData string `json:"visitorData"`
		} `json:"responseContext"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return ""
	}
	return out.ResponseContext.VisitorData
}

func (c *Client) resolveWithClient(ctx context.Context, videoID string, maxHeight int, ic innertubeClient) (*Video, error) {
	clientBody := make(map[string]any, len(ic.ClientBody)+1)
	for k, v := range ic.ClientBody {
		clientBody[k] = v
	}
	var visitorData string
	if ic.NeedsVisitorData {
		visitorData = c.fetchVisitorData(ctx, ic)
		if visitorData != "" {
			clientBody["visitorData"] = visitorData
		}
	}
	payload := map[string]any{
		"videoId":        videoID,
		"contentCheckOk": true,
		"racyCheckOk":    true,
		"context": map[string]any{
			"client": clientBody,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, playerEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ic.UserAgent)
	req.Header.Set("X-YouTube-Client-Name", ic.ID)
	req.Header.Set("X-YouTube-Client-Version", ic.Version)
	if visitorData != "" {
		req.Header.Set("X-Goog-Visitor-Id", visitorData)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("youtube (%s): %w", ic.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("youtube (%s): HTTP %d", ic.Name, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var pr playerResponse
	if err := json.Unmarshal(raw, &pr); err != nil {
		return nil, fmt.Errorf("youtube (%s): decode: %w", ic.Name, err)
	}
	if pr.PlayabilityStatus.Status != "OK" {
		reason := pr.PlayabilityStatus.Reason
		if reason == "" {
			reason = pr.PlayabilityStatus.Status
		}
		return nil, fmt.Errorf("youtube (%s): %s", ic.Name, reason)
	}

	muxed := selectMuxed(pr.StreamingData.Formats, maxHeight)
	vid := selectAdaptiveVideo(pr.StreamingData.AdaptiveFormats, maxHeight)
	aud := selectAdaptiveAudio(pr.StreamingData.AdaptiveFormats)
	if muxed == nil && vid == nil {
		return nil, fmt.Errorf("youtube (%s): no direct H.264 MP4 stream available", ic.Name)
	}

	secs, _ := strconv.Atoi(pr.VideoDetails.LengthSeconds)
	title := pr.VideoDetails.Title
	if title == "" {
		title = videoID
	}
	return &Video{
		ID:         videoID,
		Title:      title,
		Author:     pr.VideoDetails.Author,
		Duration:   time.Duration(secs) * time.Second,
		ClientName: ic.Name,
		UserAgent:  ic.UserAgent,
		Muxed:      muxed,
		Video:      vid,
		Audio:      aud,
	}, nil
}

func isH264MP4(mime string) bool {
	m := strings.ToLower(mime)
	return strings.HasPrefix(m, "video/mp4") && strings.Contains(m, "avc1")
}

func isAACMP4(mime string) bool {
	m := strings.ToLower(mime)
	return strings.HasPrefix(m, "audio/mp4") && strings.Contains(m, "mp4a")
}

func selectMuxed(formats []rawFormat, maxHeight int) *Stream {
	var best *Stream
	for _, f := range formats {
		if f.URL == "" {
			continue
		}
		m := strings.ToLower(f.MimeType)
		if !strings.HasPrefix(m, "video/mp4") || !strings.Contains(m, "avc1") || !strings.Contains(m, "mp4a") {
			continue
		}
		s := f.toStream()
		if s.Height > maxHeight && best != nil {
			continue
		}
		if best == nil || s.Height > best.Height || (s.Height == best.Height && s.Bitrate > best.Bitrate) {
			best = s
		}
	}
	return best
}

func selectAdaptiveVideo(formats []rawFormat, maxHeight int) *Stream {
	var best, smallest *Stream
	for _, f := range formats {
		if f.URL == "" || !isH264MP4(f.MimeType) {
			continue
		}
		s := f.toStream()
		if smallest == nil || s.Height < smallest.Height || (s.Height == smallest.Height && s.Bitrate < smallest.Bitrate) {
			smallest = s
		}
		if s.Height > maxHeight {
			continue
		}
		if best == nil ||
			s.Height > best.Height ||
			(s.Height == best.Height && s.FPS > best.FPS) ||
			(s.Height == best.Height && s.FPS == best.FPS && s.Bitrate > best.Bitrate) {
			best = s
		}
	}
	if best != nil {
		return best
	}
	return smallest
}

func selectAdaptiveAudio(formats []rawFormat) *Stream {
	var bestLC, bestAny *Stream
	for _, f := range formats {
		if f.URL == "" || !isAACMP4(f.MimeType) {
			continue
		}
		s := f.toStream()
		if strings.Contains(strings.ToLower(s.MimeType), "mp4a.40.2") {
			if bestLC == nil || s.Bitrate > bestLC.Bitrate {
				bestLC = s
			}
		}
		if bestAny == nil || s.Bitrate > bestAny.Bitrate {
			bestAny = s
		}
	}
	if bestLC != nil {
		return bestLC
	}
	return bestAny
}

// Search queries YouTube's InnerTube /youtubei/v1/search endpoint and returns
// up to limit matching videos.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("youtube: empty search query")
	}
	if limit <= 0 {
		limit = 5
	}
	payload := map[string]any{
		"query": query,
		"context": map[string]any{
			"client": map[string]any{
				"clientName":    "WEB",
				"clientVersion": "2.20250310.01.00",
				"hl":            "en",
				"gl":            "US",
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, searchEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/134.0.0.0 Safari/537.36")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("youtube search: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("youtube search: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("youtube search: decode: %w", err)
	}
	var results []SearchResult
	seen := map[string]bool{}
	walkSearch(root, limit, seen, &results)
	if len(results) == 0 {
		return nil, fmt.Errorf("youtube search: no videos found for %q", query)
	}
	return results, nil
}

func walkSearch(node any, limit int, seen map[string]bool, out *[]SearchResult) {
	if len(*out) >= limit {
		return
	}
	switch v := node.(type) {
	case map[string]any:
		if vr, ok := v["videoRenderer"].(map[string]any); ok {
			id, _ := vr["videoId"].(string)
			if isVideoID(id) && !seen[id] {
				seen[id] = true
				*out = append(*out, SearchResult{
					ID:       id,
					Title:    extractText(vr["title"]),
					Author:   extractText(vr["ownerText"]),
					Duration: extractText(vr["lengthText"]),
				})
				if len(*out) >= limit {
					return
				}
			}
		}
		for _, child := range v {
			walkSearch(child, limit, seen, out)
			if len(*out) >= limit {
				return
			}
		}
	case []any:
		for _, child := range v {
			walkSearch(child, limit, seen, out)
			if len(*out) >= limit {
				return
			}
		}
	}
}

func extractText(node any) string {
	m, ok := node.(map[string]any)
	if !ok {
		return ""
	}
	if s, ok := m["simpleText"].(string); ok && s != "" {
		return s
	}
	runs, ok := m["runs"].([]any)
	if !ok {
		return ""
	}
	var sb strings.Builder
	for _, r := range runs {
		if rm, ok := r.(map[string]any); ok {
			if t, ok := rm["text"].(string); ok {
				sb.WriteString(t)
			}
		}
	}
	return sb.String()
}

// DownloadStream downloads a single stream to dst. When ContentLength is known,
// it fetches in 2 MiB ranged chunks (&range=start-end) to avoid YouTube CDN
// throttling.
func (c *Client) DownloadStream(ctx context.Context, s *Stream, userAgent string, dst io.Writer, onProgress func(done, total int64)) (int64, error) {
	if s == nil || s.URL == "" {
		return 0, errors.New("youtube: empty stream URL")
	}
	if s.ContentLength <= 0 {
		return c.downloadWhole(ctx, s.URL, userAgent, dst, onProgress)
	}
	var written int64
	total := s.ContentLength
	for written < total {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		end := min(written+downloadChunkSize-1, total-1)
		sep := "&"
		if !strings.Contains(s.URL, "?") {
			sep = "?"
		}
		chunkURL := fmt.Sprintf("%s%srange=%d-%d", s.URL, sep, written, end)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, chunkURL, nil)
		if err != nil {
			return written, err
		}
		if userAgent != "" {
			req.Header.Set("User-Agent", userAgent)
		}
		req.Header.Set("Accept-Encoding", "identity")
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return written, err
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			resp.Body.Close()
			return written, fmt.Errorf("youtube: stream HTTP %d", resp.StatusCode)
		}
		n, err := copyWithProgress(ctx, dst, resp.Body, written, total, onProgress)
		resp.Body.Close()
		written += n
		if err != nil {
			return written, err
		}
		if n == 0 {
			break
		}
	}
	return written, nil
}

func (c *Client) downloadWhole(ctx context.Context, rawURL, userAgent string, dst io.Writer, onProgress func(done, total int64)) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return 0, fmt.Errorf("youtube: HTTP %d", resp.StatusCode)
	}
	return copyWithProgress(ctx, dst, resp.Body, 0, resp.ContentLength, onProgress)
}

func copyWithProgress(ctx context.Context, dst io.Writer, src io.Reader, base, total int64, onProgress func(done, total int64)) (int64, error) {
	buf := make([]byte, 32<<10)
	var copied int64
	for {
		if err := ctx.Err(); err != nil {
			return copied, err
		}
		nr, rerr := src.Read(buf)
		if nr > 0 {
			nw, werr := dst.Write(buf[:nr])
			copied += int64(nw)
			if onProgress != nil {
				onProgress(base+copied, total)
			}
			if werr != nil {
				return copied, werr
			}
			if nw != nr {
				return copied, io.ErrShortWrite
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return copied, nil
			}
			return copied, rerr
		}
	}
}

// DownloadMP4 downloads the resolved video (and audio, if adaptive) and writes
// a standard fast-start H.264 + AAC MP4 to dst.
func (c *Client) DownloadMP4(ctx context.Context, v *Video, dst io.Writer, onProgress func(stage string, done, total int64)) error {
	if v == nil {
		return errors.New("youtube: nil video")
	}
	// If only a progressive muxed MP4 is present, stream it straight to dst.
	if v.Muxed != nil && v.Video == nil {
		_, err := c.DownloadStream(ctx, v.Muxed, v.UserAgent, dst, func(done, total int64) {
			if onProgress != nil {
				onProgress("download", done, total)
			}
		})
		return err
	}
	if v.Video == nil {
		return errors.New("youtube: no video stream to download")
	}

	var vbuf bytes.Buffer
	if v.Video.ContentLength > 0 {
		vbuf.Grow(int(v.Video.ContentLength))
	}
	if _, err := c.DownloadStream(ctx, v.Video, v.UserAgent, &vbuf, func(done, total int64) {
		if onProgress != nil {
			onProgress("video", done, total)
		}
	}); err != nil {
		return fmt.Errorf("youtube: video download: %w", err)
	}
	vr := bytes.NewReader(vbuf.Bytes())
	vf, err := mp4.Open(vr, int64(vbuf.Len()))
	if err != nil {
		return fmt.Errorf("youtube: parse video mp4: %w", err)
	}
	var vTrack *mp4.Track
	for _, t := range vf.Tracks {
		if t.Kind == "vide" && len(t.Samples) > 0 {
			vTrack = t
			break
		}
	}
	if vTrack == nil {
		return errors.New("youtube: downloaded video has no video track")
	}

	inputs := []mp4.MuxTrack{{Track: vTrack, Source: vr}}

	if v.Audio != nil {
		var abuf bytes.Buffer
		if v.Audio.ContentLength > 0 {
			abuf.Grow(int(v.Audio.ContentLength))
		}
		if _, err := c.DownloadStream(ctx, v.Audio, v.UserAgent, &abuf, func(done, total int64) {
			if onProgress != nil {
				onProgress("audio", done, total)
			}
		}); err != nil {
			return fmt.Errorf("youtube: audio download: %w", err)
		}
		ar := bytes.NewReader(abuf.Bytes())
		af, err := mp4.Open(ar, int64(abuf.Len()))
		if err != nil {
			return fmt.Errorf("youtube: parse audio mp4: %w", err)
		}
		for _, t := range af.Tracks {
			if t.Kind == "soun" && len(t.Samples) > 0 {
				inputs = append(inputs, mp4.MuxTrack{Track: t, Source: ar})
				break
			}
		}
	}

	if onProgress != nil {
		onProgress("mux", 0, 0)
	}
	if _, err := mp4.Mux(dst, inputs...); err != nil {
		return fmt.Errorf("youtube: mux mp4: %w", err)
	}
	return nil
}
