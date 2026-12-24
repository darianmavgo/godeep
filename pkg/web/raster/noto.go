//go:build !windows && !darwin

package skia

import _ "embed"

// The emoji and the Arabic letters, where no system brings a font for them.
// Licences: noto/OFL-emoji.txt and noto/OFL-arabic.txt.
var (
	//go:embed noto/NotoColorEmoji.ttf
	notoEmoji []byte
	//go:embed noto/NotoSansArabic-Regular.ttf
	notoArabic []byte
	//go:embed noto/NotoSansArabic-Bold.ttf
	notoArabicBold []byte

	// Signs, mathematics and rare letters: what DejaVu Sans lacks is in the
	// others. Licences: the texts in more.
	//go:embed more/DejaVuSans.ttf
	dejaVu []byte
	//go:embed more/NotoSansSymbols2-Regular.ttf
	notoSymbols []byte
	//go:embed more/Roboto-Regular.ttf
	roboto []byte
	//go:embed more/STIXTwoMath-Regular.ttf
	stixMath []byte
)

func init() {
	emojiFont = &fallback{load: func(bool) ([]byte, error) { return notoEmoji, nil }}
	fallbacks = append(fallbacks, &fallback{load: func(bold bool) ([]byte, error) {
		if bold {
			return notoArabicBold, nil
		}
		return notoArabic, nil
	}})
	for _, b := range [][]byte{dejaVu, notoSymbols, roboto, stixMath} {
		fallbacks = append(fallbacks, &fallback{load: func(bool) ([]byte, error) { return b, nil }})
	}
}
