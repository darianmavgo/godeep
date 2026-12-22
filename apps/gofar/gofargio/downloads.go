package gofargio

import (
	"fmt"
	"image"
	"mime"
	"net/url"
	pathpkg "path"
	"strings"
	"unicode"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
)

const downloadToastH = unit.Dp(34)

type downloadResult struct {
	filename string
	size     int
	path     string
	err      error
}

type downloadToastState struct {
	visible  bool
	isError  bool
	filename string
	size     int
	path     string
	message  string
	closeBtn widget.Clickable
}

// DownloadToastMessage returns the currently visible download toast text, or
// "" when no download toast is shown.
func (w *Tab) DownloadToastMessage() string {
	if !w.downloadToast.visible {
		return ""
	}
	return w.downloadToast.message
}

// DismissDownloadToast hides the download toast bar.
func (w *Tab) DismissDownloadToast() {
	w.downloadToast.visible = false
}

func formatDownloadToast(res *downloadResult) (msg string, isErr bool) {
	if res == nil {
		return "", false
	}
	if res.err != nil {
		return fmt.Sprintf("Download failed (%s): %v", res.filename, res.err), true
	}
	return fmt.Sprintf("Saved %s (%s) -> %s", res.filename, bytesize(res.size), res.path), false
}

func (w *Tab) showDownloadToast(res *downloadResult) {
	if res == nil {
		return
	}
	msg, isErr := formatDownloadToast(res)
	w.downloadToast.visible = true
	w.downloadToast.isError = isErr
	w.downloadToast.filename = res.filename
	w.downloadToast.size = res.size
	w.downloadToast.path = res.path
	w.downloadToast.message = msg
}

func (w *Tab) downloadToastBar(gtx layout.Context) layout.Dimensions {
	if !w.downloadToast.visible {
		return layout.Dimensions{}
	}
	h := gtx.Dp(downloadToastH)
	sz := image.Pt(gtx.Constraints.Max.X, h)
	gtx.Constraints = layout.Exact(sz)

	bg := w.pal.head
	accent := w.pal.accent
	badge := "↓"
	if w.downloadToast.isError {
		accent = w.pal.code
		badge = "!"
	}

	fill(gtx, bg, sz)
	hline(gtx, w.pal.rule, 0, sz.X)
	fillAt(gtx, accent, image.Rect(0, 0, gtx.Dp(3), h))

	return layout.Inset{Left: 12, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				badgeSz := image.Pt(gtx.Dp(20), gtx.Dp(20))
				w.rounded(gtx, badgeSz, withAlpha(accent, 0x33))
				bgtx := gtx
				bgtx.Constraints = layout.Exact(badgeSz)
				return layout.Center.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
					return w.text(gtx, badge, mono, 12, accent, font.Bold)
				})
			}),
			layout.Rigid(gap(8)),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = h
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					col := w.pal.ink
					if w.downloadToast.isError {
						col = w.pal.code
					}
					return w.text(gtx, w.downloadToast.message, mono, 12, col, font.Normal)
				})
			}),
			layout.Rigid(gap(8)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return w.downloadToast.closeBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					bs := image.Pt(gtx.Dp(22), gtx.Dp(22))
					if w.downloadToast.closeBtn.Hovered() {
						rrect(gtx, bs, gtx.Dp(4), withAlpha(w.pal.ink, 0x20))
					}
					cgtx := gtx
					cgtx.Constraints = layout.Exact(bs)
					return layout.Center.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
						return w.text(gtx, "×", sans, 14, w.pal.dim, font.Normal)
					})
				})
			}),
		)
	})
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
func isDownloadResponse(contentType, contentDisposition, _ string) bool {
	if cd := strings.TrimSpace(contentDisposition); cd != "" {
		if disp, _, err := mime.ParseMediaType(cd); err == nil {
			if strings.EqualFold(disp, "attachment") {
				return true
			}
		} else if strings.HasPrefix(strings.ToLower(cd), "attachment") {
			return true
		}
	}

	mt := parseMediaType(contentType)
	if mt == "" {
		return false
	}

	// Never treat web documents, styles, scripts, JSON, XML, plain text, or
	// standard images as downloads unless Content-Disposition: attachment was set.
	if mt == "text/html" || mt == "application/xhtml+xml" ||
		mt == "text/css" ||
		mt == "application/javascript" || mt == "text/javascript" || mt == "application/x-javascript" ||
		mt == "application/json" || strings.HasSuffix(mt, "+json") ||
		mt == "text/xml" || mt == "application/xml" || strings.HasSuffix(mt, "+xml") ||
		strings.HasPrefix(mt, "text/") ||
		strings.HasPrefix(mt, "image/") {
		return false
	}

	if strings.HasPrefix(mt, "audio/") || strings.HasPrefix(mt, "video/") {
		return true
	}

	switch mt {
	case "application/zip",
		"application/x-zip-compressed",
		"application/gzip",
		"application/x-gzip",
		"application/x-tar",
		"application/x-gtar",
		"application/pdf",
		"application/octet-stream",
		"application/x-bzip2",
		"application/x-xz",
		"application/zstd",
		"application/x-7z-compressed",
		"application/vnd.rar",
		"application/wasm",
		"application/x-executable",
		"application/x-mach-binary",
		"application/x-msdownload",
		"application/dmg",
		"application/x-apple-diskimage":
		return true
	}
	return false
}

// downloadFilename determines a safe filename from Content-Disposition, the
// response URL path, and Content-Type.
func downloadFilename(contentDisposition, rawURL, contentType string) string {
	if cd := strings.TrimSpace(contentDisposition); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if fn := strings.TrimSpace(params["filename"]); fn != "" {
				if clean := SanitizeDownloadFilename(fn); clean != "" && clean != "download" {
					return clean
				}
			}
		}
	}
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Path != "" {
		seg := pathpkg.Base(u.Path)
		if seg != "" && seg != "/" && seg != "." {
			if unesc, uerr := url.PathUnescape(seg); uerr == nil {
				seg = unesc
			}
			if clean := SanitizeDownloadFilename(seg); clean != "" && clean != "download" {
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

func extForMIME(mt string) string {
	switch mt {
	case "application/zip", "application/x-zip-compressed":
		return ".zip"
	case "application/gzip", "application/x-gzip":
		return ".gz"
	case "application/x-tar", "application/x-gtar":
		return ".tar"
	case "application/pdf":
		return ".pdf"
	case "application/octet-stream":
		return ".bin"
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

