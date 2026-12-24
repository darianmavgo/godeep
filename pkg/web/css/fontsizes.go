package css

import "sync/atomic"

// fontSizes are the browser's own sizes of text and of monospace text, in px.
var fontSizes atomic.Uint64

func init() { SetFontSizes(RootFontSize, 13) }

// SetFontSizes says how large text is that no style sheet gives a size, and
// such monospace text: Chromium's default_font_size and default_fixed_font_size.
func SetFontSizes(text, fixed int) {
	if text > 0 && fixed > 0 {
		fontSizes.Store(uint64(text)<<32 | uint64(fixed))
	}
}

// InitialFontSize is the size that "medium" is, and 1rem on the root.
func InitialFontSize() float64 { return float64(fontSizes.Load() >> 32) }

// monoSize is how large the browser's own monospace text is, of its other text.
func monoSize() float64 { return float64(uint32(fontSizes.Load())) / InitialFontSize() }

// strictSizes are Chromium's kStrictFontSizeTable: xx-small to xxx-large by the
// size of medium, from 9 on.
var strictSizes = [...][8]float64{
	{9, 9, 9, 9, 11, 14, 18, 27},
	{9, 9, 9, 10, 12, 15, 20, 30},
	{9, 9, 10, 11, 13, 17, 22, 33},
	{9, 9, 10, 12, 14, 18, 24, 36},
	{9, 10, 12, 13, 16, 20, 26, 39},
	{9, 10, 12, 14, 17, 21, 28, 42},
	{9, 10, 13, 15, 18, 23, 30, 45},
	{9, 10, 13, 16, 18, 24, 32, 48},
}

// sizeFactors are kFontSizeFactors, for a medium that isn't in the table.
var sizeFactors = [8]float64{0.6, 0.75, 0.89, 1, 1.2, 1.5, 2, 3}

// keywordSize is the size of the i-th keyword, 0 for xx-small.
func keywordSize(i int) float64 {
	medium := InitialFontSize()
	if row := int(medium) - 9; row >= 0 && row < len(strictSizes) {
		return strictSizes[row][i]
	}
	return max(sizeFactors[i]*medium, 1)
}
