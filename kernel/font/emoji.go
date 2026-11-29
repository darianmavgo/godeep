package font

import (
	"image"
	"image/color"
)

// IsEmoji reports whether r is in a Unicode emoji or pictograph range.
func IsEmoji(r rune) bool {
	return (r >= 0x1F300 && r <= 0x1FAFF) ||
		(r >= 0x2600 && r <= 0x27BF) ||
		(r >= 0x23E9 && r <= 0x23FA) ||
		r == 0x231A || r == 0x231B || r == 0x2B50 || r == 0x2B55
}

// isZeroWidthEmojiMod reports variation selectors and ZWJ that modify emojis
// and should consume zero horizontal advance instead of drawing a tofu box.
func isZeroWidthEmojiMod(r rune) bool {
	return r == 0xFE0F || r == 0xFE0E || r == 0x200D
}

// emojiSprite is an 8x8 color pixel-art glyph (0 = transparent, 1 = primary,
// 2 = secondary/accent, 3 = dark detail).
type emojiSprite struct {
	c1, c2, c3 color.RGBA
	rows       [8]string
}

var (
	emYellow = color.RGBA{0xf7, 0xd1, 0x54, 0xff}
	emRed    = color.RGBA{0xf7, 0x76, 0x8e, 0xff}
	emGreen  = color.RGBA{0x9e, 0xce, 0x6a, 0xff}
	emBlue   = color.RGBA{0x7a, 0xa2, 0xf7, 0xff}
	emOrange = color.RGBA{0xff, 0x9e, 0x64, 0xff}
	emPurple = color.RGBA{0xbb, 0x9a, 0xf7, 0xff}
	emCyan   = color.RGBA{0x7d, 0xcf, 0xff, 0xff}
	emWhite  = color.RGBA{0xe0, 0xe6, 0xff, 0xff}
	emDark   = color.RGBA{0x1a, 0x1b, 0x26, 0xff}
)

var emojiSprites = map[rune]emojiSprite{
	'😀': {emYellow, emWhite, emDark, [8]string{
		"..1111..",
		".111111.",
		"11311311",
		"11111111",
		"11222211",
		"11322311",
		".111111.",
		"..1111..",
	}},
	'😊': {emYellow, emRed, emDark, [8]string{
		"..1111..",
		".111111.",
		"11311311",
		"12111121",
		"11311311",
		"11133111",
		".111111.",
		"..1111..",
	}},
	'😎': {emYellow, emDark, emCyan, [8]string{
		"..1111..",
		".111111.",
		"22222222",
		"12321232",
		"11111111",
		"11222211",
		".111111.",
		"..1111..",
	}},
	'❤': {emRed, emOrange, emDark, [8]string{
		"........",
		".11..11.",
		"11111111",
		"11111111",
		".111111.",
		"..1111..",
		"...11...",
		"........",
	}},
	'🔥': {emOrange, emYellow, emRed, [8]string{
		"....3...",
		"...31...",
		"..3113..",
		".312213.",
		".312213.",
		".312213.",
		"..3113..",
		"...33...",
	}},
	'🚀': {emWhite, emRed, emOrange, [8]string{
		".....22.",
		"....112.",
		"...1111.",
		"..1111..",
		".2111...",
		".2332...",
		"33......",
		"3.......",
	}},
	'✅': {emGreen, emWhite, emDark, [8]string{
		".111111.",
		"11111111",
		"11111211",
		"11112111",
		"12121111",
		"11211111",
		"11111111",
		".111111.",
	}},
	'❌': {emRed, emWhite, emDark, [8]string{
		"11....11",
		".11..11.",
		"..1111..",
		"...11...",
		"...11...",
		"..1111..",
		".11..11.",
		"11....11",
	}},
	'⚠': {emYellow, emDark, emOrange, [8]string{
		"...11...",
		"...11...",
		"..1221..",
		"..1221..",
		".112211.",
		".111111.",
		"11122111",
		"11111111",
	}},
	'⭐': {emYellow, emOrange, emDark, [8]string{
		"...11...",
		"...11...",
		"11111111",
		".111111.",
		"..1111..",
		".11..11.",
		"11....11",
		"........",
	}},
	'✨': {emYellow, emCyan, emWhite, [8]string{
		"...1....",
		"...1....",
		".11311..",
		"...1....",
		"...1.2..",
		"....232.",
		".....2..",
		"........",
	}},
	'📁': {emYellow, emOrange, emDark, [8]string{
		"........",
		"222.....",
		"1111111.",
		"11111111",
		"11111111",
		"11111111",
		"11111111",
		"........",
	}},
	'💻': {emCyan, emWhite, emDark, [8]string{
		"........",
		".222222.",
		".211112.",
		".211112.",
		".222222.",
		"22222222",
		"........",
		"........",
	}},
	'🔒': {emYellow, emWhite, emDark, [8]string{
		"..2222..",
		".2....2.",
		".2....2.",
		"11111111",
		"11133111",
		"11133111",
		"11111111",
		"........",
	}},
	'⚡': {emYellow, emOrange, emDark, [8]string{
		"....11..",
		"...11...",
		"..111...",
		".111111.",
		"...111..",
		"..11....",
		".11.....",
		"........",
	}},
}

// drawEmoji renders r as a color 8x8 scaled sprite into pix (BGRX) and returns
// the horizontal advance.
func (f *Face) drawEmoji(pix []byte, stride int, clip image.Rectangle, x, y int, r rune) int {
	size := max(8, f.Height-2)
	adv := max(f.Advance, size)

	sp, ok := emojiSprites[r]
	if !ok {
		// Deterministic colored badge fallback for any other Unicode emoji.
		palette := []color.RGBA{emBlue, emPurple, emCyan, emGreen, emYellow, emOrange, emRed}
		c := palette[int(r)%len(palette)]
		sp = emojiSprite{
			c1: c, c2: emWhite, c3: emDark,
			rows: [8]string{
				"..1111..",
				".111111.",
				"11211211",
				"11111111",
				"11222211",
				"11111111",
				".111111.",
				"..1111..",
			},
		}
	}

	topY := y + (f.Height-size)/2
	bounds := clip
	if stride > 0 {
		bounds = bounds.Intersect(image.Rect(0, 0, stride/4, len(pix)/stride))
	}
	for sy := 0; sy < 8; sy++ {
		y0 := topY + (sy*size)/8
		y1 := topY + ((sy+1)*size)/8
		row := sp.rows[sy]
		for sx := 0; sx < 8; sx++ {
			ch := row[sx]
			if ch == '.' {
				continue
			}
			var col color.RGBA
			switch ch {
			case '1':
				col = sp.c1
			case '2':
				col = sp.c2
			case '3':
				col = sp.c3
			}
			x0 := x + (sx*size)/8
			x1 := x + ((sx+1)*size)/8
			rect := image.Rect(x0, y0, x1, y1).Intersect(bounds)
			for py := rect.Min.Y; py < rect.Max.Y; py++ {
				prow := pix[py*stride:]
				for px := rect.Min.X; px < rect.Max.X; px++ {
					p := prow[4*px : 4*px+4]
					p[0], p[1], p[2] = col.B, col.G, col.R
				}
			}
		}
	}
	return adv
}
