// Package gofar is GoFar, godeep's pure-Go web browser and default local
// file renderer. It compiles with CGO_ENABLED=0 for GOOS=godeep,
// darwin/arm64, windows/amd64, windows/arm64, linux/amd64, and linux/arm64.
package gofar

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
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
		Name:  "gofar",
		Usage: "gofar URL|PATH: GoFar, the pure-Go browser and default local file renderer",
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

// Line is a single styled line, inline image, or table row in a document.
type Line struct {
	Text      string
	Heading   bool
	Link      bool
	Href      string
	Code      bool
	Cells     []string    // non-empty for table rows (<th>/<td> or Markdown tables)
	HeaderRow bool        // true for <thead>/<th> or Markdown table header row
	ImageSrc  string      // non-empty for <img> elements
	Image     image.Image // decoded inline image (populated by Open when fetchable)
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
		return nil, errors.New("gofar: empty target")
	}
	var (
		raw []byte
		err error
	)
	switch {
	case strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://"):
		if fetchHTTP == nil {
			return nil, errors.New("gofar: network fetch unavailable")
		}
		raw, err = fetchHTTP(ctx, target)
	case strings.HasPrefix(target, "file://"):
		if readLocal == nil {
			return nil, errors.New("gofar: local filesystem unavailable")
		}
		raw, err = readLocal(strings.TrimPrefix(target, "file://"))
	default:
		if readLocal == nil {
			return nil, errors.New("gofar: local filesystem unavailable")
		}
		raw, err = readLocal(target)
	}
	if err != nil {
		return nil, err
	}
	doc, err := DetectAndParse(target, raw)
	if err != nil {
		return nil, err
	}
	if doc.Kind == KindHTML && fetchHTTP != nil {
		loadInlineImages(ctx, target, doc, fetchHTTP)
	}
	return doc, nil
}

// loadInlineImages fetches and decodes up to 12 inline <img> elements for
// graphical rendering, resolving relative URLs against baseTarget.
func loadInlineImages(ctx context.Context, baseTarget string, doc *Document, fetchHTTP func(context.Context, string) ([]byte, error)) {
	baseURL, err := url.Parse(baseTarget)
	if err != nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") {
		return
	}
	const maxImages = 12
	loaded := 0
	for i := range doc.Lines {
		if loaded >= maxImages || ctx.Err() != nil {
			break
		}
		src := doc.Lines[i].ImageSrc
		if src == "" || strings.HasPrefix(src, "data:") {
			continue
		}
		ref, err := url.Parse(src)
		if err != nil {
			continue
		}
		resolved := baseURL.ResolveReference(ref).String()
		ictx, cancel := context.WithTimeout(ctx, 4*time.Second)
		raw, err := fetchHTTP(ictx, resolved)
		cancel()
		if err != nil || len(raw) == 0 {
			continue
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			continue
		}
		doc.Lines[i].Image = img
		loaded++
	}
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

	// 5. Markdown (.md, .markdown).
	if ext == ".md" || ext == ".markdown" {
		return &Document{
			Target: target,
			Title:  target,
			Kind:   KindText,
			Format: "markdown",
			Lines:  parseMarkdown(string(data)),
		}, nil
	}

	// 6. Plain text / JSON / source code.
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

// parseMarkdown parses CommonMark/GFM headings, fenced code blocks, rules,
// bullet lists, and pipe tables into structured Lines.
func parseMarkdown(src string) []Line {
	var lines []Line
	rawLines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	inCode := false
	inTable := false

	splitMDCells := func(s string) []string {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, "|")
		s = strings.TrimSuffix(s, "|")
		var out []string
		var cur strings.Builder
		for i := 0; i < len(s); i++ {
			if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
				cur.WriteByte('|')
				i++
				continue
			}
			if s[i] == '|' {
				out = append(out, strings.TrimSpace(cur.String()))
				cur.Reset()
				continue
			}
			cur.WriteByte(s[i])
		}
		out = append(out, strings.TrimSpace(cur.String()))
		return out
	}
	isMDSep := func(cells []string) bool {
		if len(cells) == 0 {
			return false
		}
		for _, c := range cells {
			t := strings.Trim(c, "-: ")
			if t != "" || !strings.Contains(c, "-") {
				return false
			}
		}
		return true
	}

	for _, raw := range rawLines {
		trim := strings.TrimSpace(raw)
		if strings.HasPrefix(trim, "```") {
			inCode = !inCode
			inTable = false
			continue
		}
		if inCode {
			lines = append(lines, Line{Text: raw, Code: true})
			continue
		}
		if trim == "" {
			inTable = false
			if len(lines) > 0 && lines[len(lines)-1].Text != "" && len(lines[len(lines)-1].Cells) == 0 {
				lines = append(lines, Line{})
			}
			continue
		}
		if trim == "---" || trim == "***" || trim == "___" {
			inTable = false
			lines = append(lines, Line{Text: strings.Repeat("─", 48)})
			continue
		}
		// Headings (# .. ######)
		if strings.HasPrefix(trim, "#") {
			inTable = false
			h := strings.TrimLeft(trim, "#")
			if strings.HasPrefix(h, " ") {
				lines = append(lines, Line{Text: strings.TrimSpace(h), Heading: true})
				continue
			}
		}
		// Pipe table row
		if strings.HasPrefix(trim, "|") && strings.Contains(trim[1:], "|") {
			cells := splitMDCells(trim)
			if isMDSep(cells) {
				// Mark previous row as header row if it was a table row.
				if len(lines) > 0 && len(lines[len(lines)-1].Cells) > 0 {
					lines[len(lines)-1].HeaderRow = true
				}
				inTable = true
				continue
			}
			lines = append(lines, Line{
				Text:      strings.Join(cells, " | "),
				Cells:     cells,
				HeaderRow: !inTable,
			})
			inTable = true
			continue
		}
		inTable = false
		if strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* ") {
			lines = append(lines, Line{Text: "• " + strings.TrimSpace(trim[2:])})
			continue
		}
		lines = append(lines, Line{Text: raw})
	}
	return lines
}

// parseHTML parses HTML5 using golang.org/x/net/html into structured, readable
// lines with table separators, preserved <pre> whitespace, <a href> links, and
// <img> alt/src placeholders.
func parseHTML(data []byte) (title string, lines []Line) {
	root, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return "", parsePlainText(string(data))
	}

	var cur strings.Builder
	var curHeading, curLink bool
	var curHref string

	flush := func() {
		s := strings.Join(strings.Fields(cur.String()), " ")
		cur.Reset()
		if s == "" {
			return
		}
		for _, w := range wrapText(s, 96) {
			lines = append(lines, Line{Text: w, Heading: curHeading, Link: curLink, Href: curHref})
		}
		curHref = ""
	}

	addBlank := func() {
		if len(lines) > 0 && lines[len(lines)-1].Text != "" {
			lines = append(lines, Line{})
		}
	}

	attrVal := func(n *html.Node, key string) string {
		for _, a := range n.Attr {
			if strings.EqualFold(a.Key, key) {
				return strings.TrimSpace(a.Val)
			}
		}
		return ""
	}

	isHidden := func(n *html.Node) bool {
		for _, a := range n.Attr {
			k := strings.ToLower(a.Key)
			v := strings.ToLower(strings.ReplaceAll(a.Val, " ", ""))
			if k == "hidden" || (k == "aria-hidden" && v == "true") {
				return true
			}
			if k == "style" && strings.Contains(v, "display:none") {
				return true
			}
		}
		return false
	}

	var extractText func(n *html.Node, buf *strings.Builder)
	extractText = func(n *html.Node, buf *strings.Builder) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "script" || tag == "style" || tag == "svg" || tag == "template" || isHidden(n) {
				return
			}
			if buf.Len() > 0 && !strings.HasSuffix(buf.String(), " ") {
				buf.WriteByte(' ')
			}
		} else if n.Type == html.TextNode {
			buf.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			extractText(c, buf)
		}
	}

	var walk func(n *html.Node, inTitle, heading, link, inPre bool, href string)
	walk = func(n *html.Node, inTitle, heading, link, inPre bool, href string) {
		if n.Type == html.ElementNode {
			if isHidden(n) {
				return
			}
			tag := strings.ToLower(n.Data)
			switch tag {
			case "script", "style", "noscript", "svg", "template":
				return
			case "title":
				inTitle = true
			case "h1", "h2", "h3", "h4", "h5", "h6":
				flush()
				addBlank()
				heading = true
				curHeading = true
			case "p", "div", "section", "article", "header", "footer", "nav", "main", "aside", "blockquote", "dt", "dd":
				flush()
			case "br":
				flush()
			case "hr":
				flush()
				lines = append(lines, Line{Text: strings.Repeat("─", 48)})
				return
			case "tr":
				flush()
				var cells []string
				isHdr := false
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if c.Type != html.ElementNode {
						continue
					}
					ctag := strings.ToLower(c.Data)
					if ctag == "th" || ctag == "td" {
						if ctag == "th" {
							isHdr = true
						}
						var cb strings.Builder
						extractText(c, &cb)
						cells = append(cells, strings.Join(strings.Fields(cb.String()), " "))
					}
				}
				if len(cells) > 0 {
					lines = append(lines, Line{
						Text:      strings.Join(cells, " | "),
						Cells:     cells,
						HeaderRow: isHdr,
					})
				}
				return
			case "li":
				flush()
				cur.WriteString("• ")
			case "pre":
				flush()
				inPre = true
			case "img":
				alt := strings.TrimSpace(attrVal(n, "alt"))
				src := strings.TrimSpace(attrVal(n, "src"))
				if alt != "" || src != "" {
					flush()
					label := "[IMG: " + src + "]"
					if alt != "" {
						label = "[IMG: " + alt + "]"
					}
					lines = append(lines, Line{Text: label, ImageSrc: src})
				}
				return
			case "a":
				if cur.Len() > 0 && !strings.HasSuffix(cur.String(), " ") && !strings.HasSuffix(cur.String(), "(") {
					cur.WriteString("  ")
				}
				link = true
				curLink = true
				href = attrVal(n, "href")
				if href != "" {
					curHref = href
				}
			case "span", "small", "strong", "em", "b", "i", "code":
				if cur.Len() > 0 && !strings.HasSuffix(cur.String(), " ") && !strings.HasSuffix(cur.String(), "(") {
					cur.WriteByte(' ')
				}
			}
		} else if n.Type == html.TextNode {
			if inTitle {
				title += strings.TrimSpace(n.Data)
			} else if inPre {
				for _, pl := range strings.Split(strings.ReplaceAll(n.Data, "\r\n", "\n"), "\n") {
					lines = append(lines, Line{Text: pl, Code: true})
				}
			} else {
				curHeading = heading
				curLink = link
				if href != "" && curHref == "" {
					curHref = href
				}
				cur.WriteString(n.Data)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inTitle, heading, link, inPre, href)
		}
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "h1", "h2", "h3", "h4", "h5", "h6":
				flush()
				curHeading = false
				curLink = false
			case "p", "div", "section", "article", "li", "tr", "pre", "blockquote", "dt", "dd":
				flush()
				curHeading = false
				curLink = false
			case "a":
				curLink = false
			}
		}
	}
	walk(root, false, false, false, false, "")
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
	size := disp.Size()
	surf, err := disp.NewSurface(ctx, size.X, size.Y)
	if err != nil {
		return err
	}
	if err := disp.Show(ctx, surf); err != nil {
		return err
	}
	f, err := font.UI(15)
	if err != nil {
		return err
	}

	bg := color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	barBg := color.RGBA{0x24, 0x28, 0x3b, 0xff}
	fg := color.RGBA{0xc0, 0xca, 0xf5, 0xff}

	gpu.Fill(surf, surf.Bounds(), bg)
	gpu.Fill(surf, image.Rect(0, 0, size.X, 28), barBg)
	f.String(surf.Pix(), surf.Stride(), surf.Bounds(), 10, 6, doc.Title+" — q/Esc to exit", font.Bold, fg)

	img := doc.Image
	b := img.Bounds()
	iw, ih := b.Dx(), b.Dy()
	availW, availH := size.X, size.Y-28
	ox := (availW - iw) / 2
	oy := 28 + (availH-ih)/2
	if ox < 0 {
		ox = 0
	}
	if oy < 28 {
		oy = 28
	}
	pix := surf.Pix()
	stride := surf.Stride()
	for y := 0; y < ih && oy+y < size.Y; y++ {
		for x := 0; x < iw && ox+x < size.X; x++ {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if a > 0 {
				off := (oy+y)*stride + (ox+x)*4
				if off+3 < len(pix) {
					pix[off+0] = uint8(bl >> 8)
					pix[off+1] = uint8(g >> 8)
					pix[off+2] = uint8(r >> 8)
					pix[off+3] = uint8(a >> 8)
				}
			}
		}
	}
	if err := surf.Present(ctx, surf.Bounds()); err != nil {
		return err
	}
	return waitExit(ctx, keys)
}

func renderLinesDisplay(ctx context.Context, disp gpu.Display, keys <-chan byte, doc *Document) error {
	size := disp.Size()
	surf, err := disp.NewSurface(ctx, size.X, size.Y)
	if err != nil {
		return err
	}
	if err := disp.Show(ctx, surf); err != nil {
		return err
	}
	fBody, err := font.UI(15)
	if err != nil {
		return err
	}
	fHead, err := font.UI(22)
	if err != nil {
		fHead = fBody
	}

	lineH := fBody.Height + 6
	headH := fHead.Height + 10
	barH := fBody.Height + 16
	padX := 24

	bg := color.RGBA{0x12, 0x13, 0x1a, 0xff}
	barBg := color.RGBA{0x1f, 0x23, 0x35, 0xff}
	barBorder := color.RGBA{0x29, 0x2e, 0x42, 0xff}
	fg := color.RGBA{0xc0, 0xca, 0xf5, 0xff}
	headFg := color.RGBA{0xff, 0xff, 0xff, 0xff}
	linkFg := color.RGBA{0x7d, 0xcf, 0xff, 0xff}
	accentFg := color.RGBA{0x7a, 0xa2, 0xf7, 0xff}

	// Pre-scale inline images once so scrolling is silky-smooth.
	type scaledImg struct {
		img *image.NRGBA
		h   int
	}
	scaled := make([]scaledImg, len(doc.Lines))
	maxImgW := min(360, max(120, size.X-2*padX))
	maxImgH := 200
	for i, l := range doc.Lines {
		if l.Image == nil {
			continue
		}
		b := l.Image.Bounds()
		iw, ih := b.Dx(), b.Dy()
		if iw <= 0 || ih <= 0 {
			continue
		}
		dw, dh := iw, ih
		if dw > maxImgW {
			dh = dh * maxImgW / dw
			dw = maxImgW
		}
		if dh > maxImgH {
			dw = dw * maxImgH / dh
			dh = maxImgH
		}
		dw, dh = max(1, dw), max(1, dh)
		dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
		xdraw.BiLinear.Scale(dst, dst.Bounds(), l.Image, b, xdraw.Src, nil)
		scaled[i] = scaledImg{img: dst, h: dh + 10}
	}

	// Compute Y offsets for pixel-accurate scrolling.
	yOff := make([]int, len(doc.Lines)+1)
	for i, l := range doc.Lines {
		h := lineH
		switch {
		case scaled[i].img != nil:
			h = scaled[i].h
		case l.Heading:
			h = headH
		case l.Text == "":
			h = lineH / 2
		}
		yOff[i+1] = yOff[i] + h
	}
	totalH := yOff[len(doc.Lines)]
	viewH := max(1, size.Y-barH)
	maxScroll := max(0, totalH-viewH+24)

	scrollY := 0
	draw := func() error {
		gpu.Fill(surf, surf.Bounds(), bg)
		contentClip := image.Rect(0, barH, size.X, size.Y)
		for i, l := range doc.Lines {
			y := barH + 12 + yOff[i] - scrollY
			h := yOff[i+1] - yOff[i]
			if y+h < barH {
				continue
			}
			if y >= size.Y {
				break
			}
			if scaled[i].img != nil {
				gpu.DrawImage(surf, image.Pt(padX, y), scaled[i].img, contentClip)
				continue
			}
			if l.Text == "" {
				continue
			}
			if l.Heading {
				fHead.String(surf.Pix(), surf.Stride(), contentClip, padX, y, l.Text, font.Bold, headFg)
			} else if l.Link {
				fBody.String(surf.Pix(), surf.Stride(), contentClip, padX, y, l.Text, font.Regular, linkFg)
			} else {
				fBody.String(surf.Pix(), surf.Stride(), contentClip, padX, y, l.Text, font.Regular, fg)
			}
		}
		// Top browser bar
		gpu.Fill(surf, image.Rect(0, 0, size.X, barH), barBg)
		gpu.Fill(surf, image.Rect(0, barH-1, size.X, barH), barBorder)
		pct := 100
		if maxScroll > 0 {
			pct = scrollY * 100 / maxScroll
		}
		hdr := fmt.Sprintf(" GoFar  |  %s  (%d%%)  —  ↑/↓ j/k scroll, q/Esc quit", doc.Title, pct)
		fBody.String(surf.Pix(), surf.Stride(), surf.Bounds(), 10, 7, hdr, font.Bold, accentFg)
		return surf.Present(ctx, surf.Bounds())
	}

	if err := draw(); err != nil {
		return err
	}
	if keys == nil {
		return nil
	}
	esc := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case b, ok := <-keys:
			if !ok || b == 'q' || b == 'Q' || b == 0x03 {
				return nil
			}
			if esc == 1 {
				if b == '[' {
					esc = 2
					continue
				}
				return nil // bare Esc
			}
			if esc == 2 {
				esc = 0
				switch b {
				case 'A': // Up arrow
					scrollY = max(0, scrollY-lineH*2)
					_ = draw()
				case 'B': // Down arrow
					scrollY = min(maxScroll, scrollY+lineH*2)
					_ = draw()
				case '5': // PageUp
					scrollY = max(0, scrollY-viewH*3/4)
					_ = draw()
				case '6': // PageDown
					scrollY = min(maxScroll, scrollY+viewH*3/4)
					_ = draw()
				}
				continue
			}
			if b == 0x1b {
				// Peek briefly for CSI arrow/page sequences; bare Esc quits.
				select {
				case next, ok := <-keys:
					if !ok {
						return nil
					}
					if next == '[' {
						esc = 2
						continue
					}
					return nil
				case <-time.After(15 * time.Millisecond):
					return nil
				}
			}
			switch b {
			case 'j':
				scrollY = min(maxScroll, scrollY+lineH*2)
				_ = draw()
			case 'k':
				scrollY = max(0, scrollY-lineH*2)
				_ = draw()
			case ' ':
				scrollY = min(maxScroll, scrollY+viewH*3/4)
				_ = draw()
			case 'g':
				scrollY = 0
				_ = draw()
			case 'G':
				scrollY = maxScroll
				_ = draw()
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
	req.Header.Set("User-Agent", "GoFar/0.1")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

// mainProc is the godeep kernel prog.Program entry point. It renders content
// piped on Stdin (e.g. `cat index.html | gofar index.html`). For direct
// VFS/URL access with GPU rendering, use the shell `open` or `browse` builtins.
func mainProc(_ context.Context, p *proc.Proc) error {
	target := "stdin"
	if len(p.Args) > 0 {
		target = p.Args[0]
	}
	raw, err := io.ReadAll(io.LimitReader(p.Stdin, 16<<20))
	if err != nil {
		return err
	}
	doc, err := DetectAndParse(target, raw)
	if err != nil {
		return err
	}
	return RenderText(p.Stdout, doc)
}
