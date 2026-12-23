//go:build !windows && !darwin

package skia

import (
	_ "embed"

	"golang.org/x/image/font/opentype"
)

// notoCJK has the Japanese, Chinese and Korean characters, where no system
// brings a font for them. It stays in the image, and is parsed when the first
// page needs it. Licence: noto/OFL.txt.
//
//go:embed noto/NotoSansCJKjp-Regular.otf
var notoCJK []byte

func init() {
	fallbacks = append(fallbacks, &fallback{load: func(bool) (*opentype.Font, error) { return opentype.Parse(notoCJK) }})
}
