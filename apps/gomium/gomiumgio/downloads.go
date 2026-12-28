package gomiumgio

import (
	"mime"
	"net/url"
	pathpkg "path"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/darianmavgo/gomium/web/content"
)

type downloadResult struct {
	filename string
	size     int
	path     string
	err      error

	// for chrome://downloads
	url, kind string
	from      string // see ledBy
	why       string // what err is called there
	start     time.Time

	on    *arrival          // it is on its way, or was
	again content.WindowAsk // how to get it once more; without an address: not at all
}

func parseMediaType(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if mt, _, err := mime.ParseMediaType(raw); err == nil {
		return strings.ToLower(strings.TrimSpace(mt))
	}
	if semi := strings.IndexByte(raw, ';'); semi >= 0 {
		raw = raw[:semi]
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

// isDownloadResponse reports whether an HTTP response should be saved as a
// file download instead of rendered in the tab.
func isDownloadResponse(contentType, contentDisposition string, body []byte) bool {
	if cd := strings.TrimSpace(contentDisposition); cd != "" {
		if disp, _, err := mime.ParseMediaType(cd); err == nil {
			if strings.EqualFold(disp, "attachment") {
				return true
			}
		} else if strings.HasPrefix(strings.ToLower(cd), "attachment") {
			return true
		}
	}

	return !content.Shown(contentType, body)
}

// downloadFilename determines a safe filename from Content-Disposition, the
// name that the link had, the response URL path, and Content-Type.
func downloadFilename(contentDisposition, suggested, rawURL, contentType string) string {
	if cd := strings.TrimSpace(contentDisposition); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if fn := strings.TrimSpace(params["filename"]); fn != "" {
				if clean := SanitizeDownloadFilename(fn); clean != "" && clean != "download" {
					return clean
				}
			}
		}
	}
	if suggested = strings.TrimSpace(suggested); suggested != "" {
		if clean := SanitizeDownloadFilename(strings.NewReplacer("/", "_", "\\", "_").Replace(suggested)); clean != "" && clean != "download" {
			if pathpkg.Ext(clean) == "" {
				clean += extForMIME(parseMediaType(contentType))
			}
			return clean
		}
	}
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Path != "" {
		seg := pathpkg.Base(u.Path)
		if seg != "" && seg != "/" && seg != "." {
			if unesc, uerr := url.PathUnescape(seg); uerr == nil {
				seg = unesc
			}
			if clean := SanitizeDownloadFilename(seg); clean != "" && clean != "download" {
				if pathpkg.Ext(clean) == "" {
					clean += extForMIME(parseMediaType(contentType))
				}
				return clean
			}
		}
	}
	ext := extForMIME(parseMediaType(contentType))
	return "download" + ext
}

// SanitizeDownloadFilename strips directory traversal, path separators,
// control characters, and unsafe filesystem characters from a download name.
func SanitizeDownloadFilename(name string) string {
	s := strings.TrimSpace(name)
	// Strip any leading directory components from both POSIX and Windows paths.
	if i := strings.LastIndexAny(s, "/\\"); i >= 0 {
		s = s[i+1:]
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			continue
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	out = strings.Trim(out, ".")
	out = strings.TrimSpace(out)
	if out == "" || out == "." || out == ".." {
		return "download"
	}
	// Cap overly long names while keeping extension intact.
	runes := []rune(out)
	const maxLen = 180
	if len(runes) > maxLen {
		ext := pathpkg.Ext(out)
		extRunes := []rune(ext)
		if len(extRunes) > 0 && len(extRunes) < 20 {
			out = string(runes[:maxLen-len(extRunes)]) + ext
		} else {
			out = string(runes[:maxLen])
		}
	}
	return out
}

// extForMIME is the ending of a file of that type that has none (net::GenerateSafeFileName),
// which Chromium asks Windows for where it runs there.
func extForMIME(mt string) string {
	switch mt {
	case "text/html":
		if runtime.GOOS == "windows" {
			return ".htm"
		}
		return ".html"
	case "text/plain":
		return ".txt"
	case "text/csv":
		return ".csv"
	case "application/json":
		return ".json"
	case "application/msword":
		return ".doc"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/svg+xml":
		return ".svg"
	case "application/zip", "application/x-zip-compressed":
		return ".zip"
	case "application/gzip", "application/x-gzip":
		return ".gz"
	case "application/x-tar", "application/x-gtar":
		return ".tar"
	case "application/pdf":
		return ".pdf"
	case "audio/mpeg":
		return ".mp3"
	case "audio/ogg":
		return ".ogg"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	}
	return ""
}
