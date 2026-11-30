// Package webbrowser implements godeep's built-in pure-Go web browser and
// default local file renderer. It compiles with CGO_ENABLED=0 for
// GOOS=godeep, darwin/arm64, windows/amd64, windows/arm64, linux/amd64, and
// linux/arm64.
package webbrowser

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"

	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{
		Name:  "webbrowser",
		Usage: "webbrowser URL|PATH: pure-Go browser and default local file renderer",
		Main:  mainProc,
	})
}

// Kind identifies the detected document type.
type Kind int

const (
	KindText Kind = iota
	KindHTML
	KindImage
	KindPDF
	KindSQLite
)

func (k Kind) String() string {
	switch k {
	case KindHTML:
		return "html"
	case KindImage:
		return "image"
	case KindPDF:
		return "pdf"
	case KindSQLite:
		return "sqlite3"
	default:
		return "text"
	}
}

// Line is a single styled line in a text/HTML/metadata document.
type Line struct {
	Text    string
	Heading bool
	Link    bool
}

// Document is the parsed, display-ready representation of a local file or URL.
type Document struct {
	Target string
	Title  string
	Kind   Kind
	Format string // e.g. "png", "jpeg", "webp", "pdf-1.7", "sqlite3"
	Lines  []Line
	Image  image.Image
}

// Open loads and parses a local file path, file:// URL, or http(s):// URL.
func Open(
	ctx context.Context,
	target string,
	readLocal func(path string) ([]byte, error),
	fetchHTTP func(ctx context.Context, u string) ([]byte, error),
) (*Document, error) {
	if target == "" {
		return nil, errors.New("webbrowser: empty target")
	}
	var (
		raw []byte
		err error
	)
	switch {
	case strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://"):
		if fetchHTTP == nil {
			return nil, errors.New("webbrowser: network fetch unavailable")
		}
		raw, err = fetchHTTP(ctx, target)
	case strings.HasPrefix(target, "file://"):
		if readLocal == nil {
			return nil, errors.New("webbrowser: local filesystem unavailable")
		}
		raw, err = readLocal(strings.TrimPrefix(target, "file://"))
	default:
		if readLocal == nil {
			return nil, errors.New("webbrowser: local filesystem unavailable")
		}
		raw, err = readLocal(target)
	}
	if err != nil {
		return nil, err
	}
	return DetectAndParse(target, raw)
}

// DetectAndParse inspects raw bytes (and filename hints) and parses the content
// without any external plugins.
func DetectAndParse(target string, data []byte) (*Document, error) {
	// 1. SQLite3 database ("SQLite format 3\x00").
	if len(data) >= 100 && string(data[:16]) == "SQLite format 3\x00" {
		return parseSQLite(target, data), nil
	}

	// 2. PDF ("%PDF-").
	if len(data) >= 5 && bytes.HasPrefix(data, []byte("%PDF-")) {
		return parsePDF(target, data), nil
	}

	// 3. Images (PNG, JPEG, GIF, BMP, TIFF, WebP).
	if img, format, err := image.Decode(bytes.NewReader(data)); err == nil {
		b := img.Bounds()
		title := fmt.Sprintf("%s (%s %dx%d)", target, format, b.Dx(), b.Dy())
		return &Document{
			Target: target,
			Title:  title,
			Kind:   KindImage,
			Format: format,
			Image:  img,
			Lines: []Line{
				{Text: title, Heading: true},
				{Text: fmt.Sprintf("Format: %s  Dimensions: %dx%d  Size: %d bytes", format, b.Dx(), b.Dy(), len(data))},
			},
		}, nil
	}

	// 4. HTML (by extension or content sniff).
	ext := strings.ToLower(filepath.Ext(target))
	if ext == ".html" || ext == ".htm" || looksLikeHTML(data) {
		title, lines := parseHTML(data)
		if title == "" {
			title = target
		}
		return &Document{
			Target: target,
			Title:  title,
			Kind:   KindHTML,
			Format: "html5",
			Lines:  lines,
		}, nil
	}

	// 5. Plain text / Markdown / JSON / source code.
	return &Document{
		Target: target,
		Title:  target,
		Kind:   KindText,
		Format: "text",
		Lines:  parsePlainText(string(data)),
	}, nil
}

func looksLikeHTML(data []byte) bool {
	s := strings.ToLower(strings.TrimSpace(string(data[:min(len(data), 512)])))
	return strings.HasPrefix(s, "<!doctype html") ||
		strings.HasPrefix(s, "<html") ||
		strings.Contains(s, "<head") ||
		strings.Contains(s, "<body")
}

func parseSQLite(target string, data []byte) *Document {
	pageSize := int(binary.BigEndian.Uint16(data[16:18]))
	if pageSize == 1 {
		pageSize = 65536
	}
	pageCount := binary.BigEndian.Uint32(data[28:32])
	encCode := binary.BigEndian.Uint32(data[56:60])
	enc := "UTF-8"
	switch encCode {
	case 2:
		enc = "UTF-16le"
	case 3:
		enc = "UTF-16be"
	}
	return &Document{
		Target: target,
		Title:  fmt.Sprintf("%s (SQLite3)", target),
		Kind:   KindSQLite,
		Format: "sqlite3",
		Lines: []Line{
			{Text: fmt.Sprintf("SQLite3 Database: %s", target), Heading: true},
			{Text: fmt.Sprintf("Page size: %d bytes | Pages: %d | Encoding: %s", pageSize, pageCount, enc)},
			{Text: fmt.Sprintf("Total size: %d bytes", len(data))},
		},
	}
}

func parsePDF(target string, data []byte) *Document {
	ver := "1.x"
	if nl := bytes.IndexAny(data[:min(len(data), 32)], "\r\n"); nl > 5 {
		ver = string(data[5:nl])
	}
	pages := bytes.Count(data, []byte("/Type /Page")) - bytes.Count(data, []byte("/Type /Pages"))
	if pages < 0 {
		pages = 0
	}
	return &Document{
		Target: target,
		Title:  fmt.Sprintf("%s (PDF %s)", target, ver),
		Kind:   KindPDF,
		Format: "pdf-" + ver,
		Lines: []Line{
			{Text: fmt.Sprintf("PDF Document: %s (PDF %s)", target, ver), Heading: true},
			{Text: fmt.Sprintf("Estimated pages: %d | Size: %d bytes", pages, len(data))},
		},
	}
}

func parsePlainText(src string) []Line {
	var lines []Line
	for _, raw := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		if raw == "" {
			lines = append(lines, Line{})
			continue
		}
		for _, w := range wrapText(raw, 96) {
			lines = append(lines, Line{Text: w})
		}
	}
	return lines
}

// parseHTML parses HTML5 using golang.org/x/net/html into styled wrapped lines.
func parseHTML(data []byte) (title string, lines []Line) {
	root, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return "", parsePlainText(string(data))
	}

	var cur strings.Builder
	var curHeading, curLink bool

	flush := func() {
		s := strings.Join(strings.Fields(cur.String()), " ")
		cur.Reset()
		if s == "" {
			return
		}
		for _, w := range wrapText(s, 96) {
			lines = append(lines, Line{Text: w, Heading: curHeading, Link: curLink})
		}
	}

	var walk func(n *html.Node, inTitle, heading, link bool)
	walk = func(n *html.Node, inTitle, heading, link bool) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			switch tag {
			case "script", "style", "noscript":
				return
			case "title":
				inTitle = true
			case "h1", "h2", "h3", "h4", "h5", "h6":
				flush()
				heading = true
				curHeading = true
			case "p", "div", "section", "article", "header", "footer", "br", "tr", "pre", "blockquote":
				flush()
			case "li":
				flush()
				cur.WriteString("• ")
			case "a":
				link = true
				curLink = true
			}
		} else if n.Type == html.TextNode {
			if inTitle {
				title += strings.TrimSpace(n.Data)
			} else {
				curHeading = heading
				curLink = link
				cur.WriteString(n.Data)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inTitle, heading, link)
		}
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "h1", "h2", "h3", "h4", "h5", "h6", "p", "div", "li", "tr", "pre", "blockquote":
				flush()
				curHeading = false
				curLink = false
			case "a":
				curLink = false
			}
		}
	}
	walk(root, false, false, false)
	flush()
	return strings.TrimSpace(title), lines
}

func wrapText(s string, width int) []string {
	if width <= 0 || len(s) <= width {
		return []string{s}
	}
	var out []string
	for len(s) > width {
		cut := strings.LastIndexByte(s[:width], ' ')
		if cut <= 0 {
			cut = width
		}
		out = append(out, strings.TrimSpace(s[:cut]))
		s = strings.TrimSpace(s[cut:])
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}

// RenderText writes a clean text representation of doc to w.
func RenderText(w io.Writer, doc *Document) error {
	if _, err := fmt.Fprintf(w, "=== %s ===\n", doc.Title); err != nil {
		return err
	}
	for _, l := range doc.Lines {
		if _, err := fmt.Fprintln(w, l.Text); err != nil {
			return err
		}
	}
	return nil
}

// RenderDisplay renders doc interactively on a godeep gpu.Display.
func RenderDisplay(ctx context.Context, disp gpu.Display, keys <-chan byte, doc *Document) error {
	if doc.Kind == KindImage && doc.Image != nil {
		return renderImageDisplay(ctx, disp, keys, doc)
	}
	return renderLinesDisplay(ctx, disp, keys, doc)
}

func renderImageDisplay(ctx context.Context, disp gpu.Display, keys <-chan byte, doc *Document) error {
	surf := disp.Surface()
	w, h := surf.Width, surf.Height
	bg := color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	barBg := color.RGBA{0x24, 0x28, 0x3b, 0xff}
	fg := color.RGBA{0xc0, 0xca, 0xf5, 0xff}

	gpu.FillRect(surf, 0, 0, w, h, bg)
	gpu.FillRect(surf, 0, 0, w, 28, barBg)
	face := font.Mono14()
	face.DrawString(surf, 10, 6, doc.Title+" — q/Esc to exit", fg)

	img := doc.Image
	b := img.Bounds()
	iw, ih := b.Dx(), b.Dy()
	availW, availH := w, h-28
	ox := (availW - iw) / 2
	oy := 28 + (availH-ih)/2
	if ox < 0 {
		ox = 0
	}
	if oy < 28 {
		oy = 28
	}
	for y := 0; y < ih && oy+y < h; y++ {
		for x := 0; x < iw && ox+x < w; x++ {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if a > 0 {
				surf.Set(ox+x, oy+y, color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8), uint8(a >> 8)})
			}
		}
	}
	if err := disp.Flush(ctx, 0, 0, w, h); err != nil {
		return err
	}
	return waitExit(ctx, keys)
}

func renderLinesDisplay(ctx context.Context, disp gpu.Display, keys <-chan byte, doc *Document) error {
	surf := disp.Surface()
	w, h := surf.Width, surf.Height
	face := font.Mono14()
	lineH := face.Height() + 4
	barH := lineH + 12
	rows := (h - barH - 8) / lineH
	if rows < 1 {
		rows = 1
	}

	bg := color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	barBg := color.RGBA{0x24, 0x28, 0x3b, 0xff}
	fg := color.RGBA{0xc0, 0xca, 0xf5, 0xff}
	headFg := color.RGBA{0x7a, 0xa2, 0xf7, 0xff}
	linkFg := color.RGBA{0x9e, 0xce, 0x6a, 0xff}

	scroll := 0
	draw := func() error {
		gpu.FillRect(surf, 0, 0, w, h, bg)
		gpu.FillRect(surf, 0, 0, w, barH, barBg)
		hdr := fmt.Sprintf(" %s [%s] (%d/%d) — j/k scroll, q/Esc quit", doc.Title, doc.Kind, scroll+1, max(len(doc.Lines), 1))
		face.DrawString(surf, 8, 6, hdr, headFg)
		for i := 0; i < rows && scroll+i < len(doc.Lines); i++ {
			l := doc.Lines[scroll+i]
			c := fg
			if l.Heading {
				c = headFg
			} else if l.Link {
				c = linkFg
			}
			face.DrawString(surf, 12, barH+6+i*lineH, l.Text, c)
		}
		return disp.Flush(ctx, 0, 0, w, h)
	}

	if err := draw(); err != nil {
		return err
	}
	if keys == nil {
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case b, ok := <-keys:
			if !ok || b == 'q' || b == 'Q' || b == 0x1b || b == 0x03 {
				return nil
			}
			switch b {
			case 'j', ' ':
				if scroll+rows < len(doc.Lines) {
					scroll++
					_ = draw()
				}
			case 'k':
				if scroll > 0 {
					scroll--
					_ = draw()
				}
			}
		}
	}
}

func waitExit(ctx context.Context, keys <-chan byte) error {
	if keys == nil {
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case b, ok := <-keys:
			if !ok || b == 'q' || b == 'Q' || b == 0x1b || b == 0x03 {
				return nil
			}
		}
	}
}

// DefaultHTTPFetch fetches a URL using standard net/http (for standalone OS builds).
func DefaultHTTPFetch(ctx context.Context, u string) ([]byte, error) {
	c := &http.Client{Timeout: 20 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "godeep-webbrowser/0.1")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

// mainProc is the godeep kernel prog.Program entry point.
func mainProc(ctx context.Context, p *proc.Proc) error {
	if len(p.Args) < 1 {
		return errors.New("usage: webbrowser URL|PATH")
	}
	target := p.Args[0]

	readLocal := func(path string) ([]byte, error) {
		if p.NS == nil {
			return nil, errors.New("webbrowser: no VFS namespace")
		}
		f, rel, err := p.NS.Resolve(path)
		if err != nil {
			return nil, err
		}
		return fs.ReadFile(f, rel)
	}

	fetchHTTP := func(ctx context.Context, u string) ([]byte, error) {
		if p.Net == nil {
			return nil, errors.New("webbrowser: no network capability")
		}
		tr := &http.Transport{
			DialContext: func(dctx context.Context, _, addr string) (net.Conn, error) {
				return p.Net.Dial(dctx, "tcp", addr)
			},
			TLSClientConfig: &tls.Config{},
		}
		c := &http.Client{Timeout: 20 * time.Second, Transport: tr}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "godeep-webbrowser/0.1")
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	}

	doc, err := Open(ctx, target, readLocal, fetchHTTP)
	if err != nil {
		return err
	}
	return RenderText(p.Stdout, doc)
}
