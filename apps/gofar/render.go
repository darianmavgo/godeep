package gofar

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"strings"

	xdraw "golang.org/x/image/draw"

	"godeep/kernel/font"
	"godeep/kernel/gpu"
)

type linkBox struct {
	rect image.Rectangle
	href string
}

// pageItem is a laid-out visual block in GoFar's graphical renderer.
type pageItem interface {
	height() int
	draw(surf gpu.Surface, clip image.Rectangle, y int) []linkBox
}

type textBlock struct {
	text   string
	href   string
	face   *font.Face
	weight font.Style
	col    color.RGBA
	x      int
	center bool
	pill   bool
	pillBg color.RGBA
	h      int
	winW   int
}

func (t *textBlock) height() int { return t.h }

func (t *textBlock) draw(surf gpu.Surface, clip image.Rectangle, y int) []linkBox {
	if t.text == "" {
		return nil
	}
	tw := t.face.Width(t.text)
	x := t.x
	if t.center {
		x = max(16, (t.winW-tw)/2)
	}
	if t.pill {
		px, py := 18, 8
		r := image.Rect(x-px, y, x+tw+px, y+t.face.Height+2*py)
		gpu.Fill(surf, r.Intersect(clip), t.pillBg)
		t.face.String(surf.Pix(), surf.Stride(), clip, x, y+py, t.text, t.weight, t.col)
		if t.href != "" {
			return []linkBox{{rect: r.Intersect(clip), href: t.href}}
		}
		return nil
	}
	t.face.String(surf.Pix(), surf.Stride(), clip, x, y, t.text, t.weight, t.col)
	if t.href != "" {
		r := image.Rect(x, y, x+tw, y+t.face.Height+4).Intersect(clip)
		if !r.Empty() {
			return []linkBox{{rect: r, href: t.href}}
		}
	}
	return nil
}

type imageBlock struct {
	img    *image.NRGBA
	href   string
	x      int
	center bool
	winW   int
	h      int
}

func (b *imageBlock) height() int { return b.h }

func (b *imageBlock) draw(surf gpu.Surface, clip image.Rectangle, y int) []linkBox {
	if b.img == nil {
		return nil
	}
	x := b.x
	if b.center {
		x = max(16, (b.winW-b.img.Bounds().Dx())/2)
	}
	gpu.DrawImage(surf, image.Pt(x, y), b.img, clip)
	if b.href != "" {
		r := image.Rect(x, y, x+b.img.Bounds().Dx(), y+b.img.Bounds().Dy()).Intersect(clip)
		if !r.Empty() {
			return []linkBox{{rect: r, href: b.href}}
		}
	}
	return nil
}

type mediaCard struct {
	thumb    *image.NRGBA
	href     string
	duration string
	title    []string
	meta     string
}

type cardGridRow struct {
	cards   []mediaCard
	cols    int
	padX    int
	gap     int
	colW    int
	thumbH  int
	fTitle  *font.Face
	fMeta   *font.Face
	rowH    int
}

func (r *cardGridRow) height() int { return r.rowH }

func (r *cardGridRow) draw(surf gpu.Surface, clip image.Rectangle, y int) []linkBox {
	titleFg := color.RGBA{0xf3, 0xf4, 0xf6, 0xff}
	metaFg := color.RGBA{0x9c, 0xa3, 0xaf, 0xff}
	badgeBg := color.RGBA{0x0a, 0x0a, 0x0e, 0xff}
	var out []linkBox

	for i, c := range r.cards {
		x := r.padX + i*(r.colW+r.gap)
		if c.thumb != nil {
			gpu.DrawImage(surf, image.Pt(x, y), c.thumb, clip)
		} else {
			gpu.Fill(surf, image.Rect(x, y, x+r.colW, y+r.thumbH).Intersect(clip), color.RGBA{0x1c, 0x1d, 0x24, 0xff})
		}
		if c.duration != "" {
			bw := r.fMeta.Width(c.duration) + 10
			bh := r.fMeta.Height + 4
			bx := x + r.colW - bw - 6
			by := y + r.thumbH - bh - 6
			gpu.Fill(surf, image.Rect(bx, by, bx+bw, by+bh).Intersect(clip), badgeBg)
			r.fMeta.String(surf.Pix(), surf.Stride(), clip, bx+5, by+2, c.duration, font.Bold, titleFg)
		}
		ty := y + r.thumbH + 8
		for _, tl := range c.title {
			r.fTitle.String(surf.Pix(), surf.Stride(), clip, x, ty, tl, font.Bold, titleFg)
			ty += r.fTitle.Height + 3
		}
		if c.meta != "" {
			r.fMeta.String(surf.Pix(), surf.Stride(), clip, x, ty+2, c.meta, font.Regular, metaFg)
		}
		if c.href != "" {
			cr := image.Rect(x, y, x+r.colW, y+r.rowH-12).Intersect(clip)
			if !cr.Empty() {
				out = append(out, linkBox{rect: cr, href: c.href})
			}
		}
	}
	return out
}

// buildPageLayout turns doc.Lines into rich visual blocks (centered hero,
// circular avatar, pill CTA button, and 3-column media card grids).
func buildPageLayout(doc *Document, winW int, fHero, fHead, fBody, fMeta *font.Face) ([]pageItem, []int, int) {
	padX := 32
	if winW < 700 {
		padX = 16
	}
	fg := color.RGBA{0xd1, 0xd5, 0xdb, 0xff}
	headFg := color.RGBA{0xff, 0xff, 0xff, 0xff}
	mutedFg := color.RGBA{0x9c, 0xa3, 0xaf, 0xff}
	linkFg := color.RGBA{0x7d, 0xcf, 0xff, 0xff}
	ctaBg := color.RGBA{0xea, 0x58, 0x0c, 0xff}

	var items []pageItem
	n := len(doc.Lines)
	inHero := false
	heroDone := false

	for i := 0; i < n; {
		l := doc.Lines[i]

		// Hero avatar (image followed by a Heading, skipping any blank separator line)
		if l.Image != nil && !heroDone && nextNonBlankIsHeading(doc.Lines[i+1:]) {
			av := scaleCircleAvatar(l.Image, 88)
			items = append(items, &imageBlock{img: av, center: true, winW: winW, h: 100})
			inHero = true
			i++
			continue
		}

		// Detect a sequence of media cards (image + caption text) and lay out in a 3-col grid.
		if l.Image != nil && i+1 < n && !doc.Lines[i+1].Heading {
			// Check if there are at least 2 card images ahead (or we're past the hero).
			if heroDone || countFollowingImages(doc.Lines[i:]) >= 2 {
				cols := 3
				if winW < 780 {
					cols = 2
				}
				if winW < 480 {
					cols = 1
				}
				gap := 18
				colW := max(120, (winW-2*padX-(cols-1)*gap)/cols)
				thumbH := colW * 9 / 16
				var cards []mediaCard
				for i < n && doc.Lines[i].Image != nil {
					cardHref := doc.Lines[i].Href
					img := scaleCover(doc.Lines[i].Image, colW, thumbH)
					i++
					var captionParts []string
					for i < n && doc.Lines[i].Image == nil && !doc.Lines[i].Heading && len(captionParts) < 4 {
						t := strings.TrimSpace(doc.Lines[i].Text)
						if t == "" {
							i++
							break
						}
						if cardHref == "" && doc.Lines[i].Href != "" {
							cardHref = doc.Lines[i].Href
						}
						captionParts = append(captionParts, t)
						i++
					}
					dur, title, meta := splitCardText(strings.Join(captionParts, " "))
					titleLines := wrapByPixels(title, fBody, font.Bold, colW)
					if len(titleLines) > 2 {
						titleLines = titleLines[:2]
					}
					cards = append(cards, mediaCard{thumb: img, href: cardHref, duration: dur, title: titleLines, meta: meta})
				}
				for start := 0; start < len(cards); start += cols {
					end := min(len(cards), start+cols)
					rowCards := cards[start:end]
					maxTitleLines := 1
					for _, c := range rowCards {
						if len(c.title) > maxTitleLines {
							maxTitleLines = len(c.title)
						}
					}
					rowH := thumbH + 8 + maxTitleLines*(fBody.Height+3) + fMeta.Height + 22
					items = append(items, &cardGridRow{
						cards: rowCards, cols: cols, padX: padX, gap: gap,
						colW: colW, thumbH: thumbH, fTitle: fBody, fMeta: fMeta, rowH: rowH,
					})
				}
				continue
			}
		}

		// Standalone image
		if l.Image != nil {
			b := l.Image.Bounds()
			dw, dh := b.Dx(), b.Dy()
			maxW := min(480, winW-2*padX)
			if dw > maxW {
				dh = dh * maxW / max(1, dw)
				dw = maxW
			}
			if dh > 260 {
				dw = dw * 260 / max(1, dh)
				dh = 260
			}
			dst := image.NewNRGBA(image.Rect(0, 0, max(1, dw), max(1, dh)))
			xdraw.BiLinear.Scale(dst, dst.Bounds(), l.Image, b, xdraw.Src, nil)
			items = append(items, &imageBlock{img: dst, x: padX, winW: winW, h: dh + 12})
			i++
			continue
		}

		// Heading
		if l.Heading {
			f := fHead
			if inHero {
				f = fHero
			}
			items = append(items, &textBlock{
				text: l.Text, face: f, weight: font.Bold, col: headFg,
				x: padX, center: inHero, winW: winW, h: f.Height + 10,
			})
			i++
			continue
		}

		// CTA pill button inside hero (e.g. "Subscribe on YouTube")
		if inHero && l.Link && len(l.Text) > 0 && len(l.Text) <= 32 {
			items = append(items, &textBlock{
				text: l.Text, href: l.Href, face: fBody, weight: font.Bold, col: headFg,
				center: true, pill: true, pillBg: ctaBg, winW: winW, h: fBody.Height + 34,
			})
			inHero = false
			heroDone = true
			i++
			continue
		}

		// Regular text / link
		if strings.TrimSpace(l.Text) == "" {
			items = append(items, &textBlock{h: 10})
			i++
			continue
		}
		col := fg
		if inHero {
			col = mutedFg
		} else if l.Link {
			col = linkFg
		}
		items = append(items, &textBlock{
			text: l.Text, href: l.Href, face: fBody, weight: font.Regular, col: col,
			x: padX, center: inHero, winW: winW, h: fBody.Height + 6,
		})
		i++
	}

	yOff := make([]int, len(items)+1)
	for i, it := range items {
		yOff[i+1] = yOff[i] + it.height()
	}
	return items, yOff, yOff[len(items)]
}

func nextNonBlankIsHeading(lines []Line) bool {
	for _, l := range lines {
		if l.Image != nil {
			return false
		}
		if strings.TrimSpace(l.Text) == "" {
			continue
		}
		return l.Heading
	}
	return false
}

func countFollowingImages(lines []Line) int {
	n := 0
	for _, l := range lines {
		if l.Image != nil {
			n++
		}
	}
	return n
}

func scaleCover(src image.Image, w, h int) *image.NRGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return nil
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	return dst
}

func scaleCircleAvatar(src image.Image, sz int) *image.NRGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return nil
	}
	// Center-crop to a square so portraits aren't squished horizontally.
	side := min(sw, sh)
	ox := b.Min.X + (sw-side)/2
	oy := b.Min.Y + (sh-side)/2
	crop := image.Rect(ox, oy, ox+side, oy+side)
	dst := image.NewNRGBA(image.Rect(0, 0, sz, sz))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, crop, xdraw.Src, nil)
	cx, cy := float64(sz)/2, float64(sz)/2
	r2 := cx * cx
	for y := 0; y < sz; y++ {
		for x := 0; x < sz; x++ {
			dx := float64(x) + 0.5 - cx
			dy := float64(y) + 0.5 - cy
			if dx*dx+dy*dy > r2 {
				off := dst.PixOffset(x, y)
				dst.Pix[off+3] = 0
			}
		}
	}
	return dst
}

func splitCardText(s string) (duration, title, meta string) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return "", "", ""
	}
	if strings.Contains(fields[0], ":") && len(fields[0]) <= 8 {
		duration = fields[0]
		fields = fields[1:]
	}
	rest := strings.Join(fields, " ")
	if idx := strings.Index(rest, " · "); idx > 0 {
		// Split views/age metadata from the title.
		before := rest[:idx]
		if sp := strings.LastIndex(before, " "); sp > 0 {
			// Check if the word before " · " is "view"/"views".
			w := before[sp+1:]
			if w == "view" || w == "views" {
				if sp2 := strings.LastIndex(before[:sp], " "); sp2 > 0 {
					title = strings.TrimSpace(before[:sp2])
					meta = strings.TrimSpace(rest[sp2+1:])
					return duration, title, meta
				}
			}
		}
	}
	return duration, rest, ""
}

func wrapByPixels(s string, f *font.Face, w font.Style, maxW int) []string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return nil
	}
	var out []string
	cur := words[0]
	for _, wd := range words[1:] {
		cand := cur + " " + wd
		if f.Width(cand) <= maxW {
			cur = cand
		} else {
			out = append(out, cur)
			cur = wd
		}
	}
	return append(out, cur)
}

// gpuMemSurface is a CPU-backed gpu.Surface for offscreen PNG rendering.
type gpuMemSurface struct {
	w, h int
	pix  []byte
}

func (s *gpuMemSurface) Bounds() image.Rectangle                   { return image.Rect(0, 0, s.w, s.h) }
func (s *gpuMemSurface) Pix() []byte                               { return s.pix }
func (s *gpuMemSurface) Stride() int                               { return 4 * s.w }
func (s *gpuMemSurface) Present(context.Context, image.Rectangle) error { return nil }

// RenderToRGBA renders doc into an *image.RGBA of size w×h at scrollY, using
// the exact same layout engine as RenderDisplay (for visual diffing against Chrome).
func RenderToRGBA(doc *Document, w, h, scrollY int) (*image.RGBA, error) {
	fHero, err := font.UI(28)
	if err != nil {
		return nil, err
	}
	fHead, err := font.UI(20)
	if err != nil {
		fHead = fHero
	}
	fBody, err := font.UI(14)
	if err != nil {
		return nil, err
	}
	fMeta, err := font.UI(12)
	if err != nil {
		fMeta = fBody
	}

	surf := &gpuMemSurface{w: w, h: h, pix: make([]byte, 4*w*h)}
	items, yOff, totalH := buildPageLayout(doc, w, fHero, fHead, fBody, fMeta)
	barH := fBody.Height + 16
	viewH := max(1, h-barH)
	maxScroll := max(0, totalH-viewH+24)
	paintPage(surf, w, h, barH, scrollY, maxScroll, doc.Title, false, fBody, items, yOff)

	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sp := surf.pix[y*surf.Stride():]
		dp := out.Pix[y*out.Stride:]
		for x := 0; x < w; x++ {
			dp[4*x+0] = sp[4*x+2]
			dp[4*x+1] = sp[4*x+1]
			dp[4*x+2] = sp[4*x+0]
			dp[4*x+3] = 0xff
		}
	}
	return out, nil
}

func paintPage(surf gpu.Surface, w, h, barH, scrollY, maxScroll int, title string, canBack bool, fBody *font.Face, items []pageItem, yOff []int) []linkBox {
	bg := color.RGBA{0x0d, 0x0e, 0x12, 0xff}
	barBg := color.RGBA{0x16, 0x17, 0x1d, 0xff}
	barBorder := color.RGBA{0x27, 0x29, 0x35, 0xff}
	accentFg := color.RGBA{0x7a, 0xa2, 0xf7, 0xff}
	btnBg := color.RGBA{0x24, 0x28, 0x3b, 0xff}
	white := color.RGBA{0xff, 0xff, 0xff, 0xff}

	var links []linkBox
	gpu.Fill(surf, surf.Bounds(), bg)
	clip := image.Rect(0, barH, w, h)
	for i, it := range items {
		y := barH + 16 + yOff[i] - scrollY
		ih := yOff[i+1] - yOff[i]
		if y+ih < barH {
			continue
		}
		if y >= h {
			break
		}
		links = append(links, it.draw(surf, clip, y)...)
	}
	gpu.Fill(surf, image.Rect(0, 0, w, barH), barBg)
	gpu.Fill(surf, image.Rect(0, barH-1, w, barH), barBorder)
	hx := 12
	if canBack {
		br := image.Rect(8, 4, 78, barH-4)
		gpu.Fill(surf, br, btnBg)
		fBody.String(surf.Pix(), surf.Stride(), surf.Bounds(), 16, 8, "← Back", font.Bold, white)
		links = append(links, linkBox{rect: br, href: "__back__"})
		hx = 88
	}
	pct := 100
	if maxScroll > 0 {
		pct = scrollY * 100 / maxScroll
	}
	hdr := fmt.Sprintf("GoFar  |  %s  (%d%%)  —  click links, Backspace: back, ↑/↓ scroll, q: quit", title, pct)
	fBody.String(surf.Pix(), surf.Stride(), surf.Bounds(), hx, 8, hdr, font.Bold, accentFg)
	return links
}
