//go:build darwin

package skia

import (
	"os"

	"golang.org/x/image/font/opentype"
)

func init() {
	// Load native macOS TrueType system fonts when present (100% pure Go, CGO_ENABLED=0).
	// Falls back transparently to embedded Go fonts if any system path is unavailable.
	loadBuiltins()
	loadFile := func(fam, path string, weight int, italic bool) {
		b, err := os.ReadFile(path)
		if err != nil {
			return
		}
		f, err := opentype.Parse(b)
		if err != nil {
			return
		}
		builtin[fam] = append(builtin[fam], &fontFile{f: f, weight: weight, italic: italic})
	}
	addFallbacks(
		[2]string{"/System/Library/Fonts/Apple Symbols.ttf", ""},
		[2]string{"/System/Library/Fonts/ヒラギノ角ゴシック W3.ttc", "/System/Library/Fonts/ヒラギノ角ゴシック W6.ttc"},
		[2]string{"/System/Library/Fonts/Hiragino Sans GB.ttc", ""},
		[2]string{"/System/Library/Fonts/AppleSDGothicNeo.ttc", ""},
	)
	// Sans-serif (Arial / Helvetica)
	loadFile("sys-sans", "/System/Library/Fonts/Supplemental/Arial.ttf", 400, false)
	loadFile("sys-sans", "/System/Library/Fonts/Supplemental/Arial Bold.ttf", 700, false)
	loadFile("sys-sans", "/System/Library/Fonts/Supplemental/Arial Italic.ttf", 400, true)
	loadFile("sys-sans", "/System/Library/Fonts/Supplemental/Arial Bold Italic.ttf", 700, true)
	if len(builtin["sys-sans"]) > 0 {
		for _, k := range []string{"sans-serif", "system-ui", "ui-sans-serif", "-apple-system", "blinkmacsystemfont", "helvetica", "arial"} {
			genericFamilies[k] = "sys-sans"
		}
	}
	// Serif (Georgia)
	loadFile("sys-serif", "/System/Library/Fonts/Supplemental/Georgia.ttf", 400, false)
	loadFile("sys-serif", "/System/Library/Fonts/Supplemental/Georgia Bold.ttf", 700, false)
	loadFile("sys-serif", "/System/Library/Fonts/Supplemental/Georgia Italic.ttf", 400, true)
	loadFile("sys-serif", "/System/Library/Fonts/Supplemental/Georgia Bold Italic.ttf", 700, true)
	if len(builtin["sys-serif"]) > 0 {
		for _, k := range []string{"serif", "ui-serif", "georgia", "times", "times new roman"} {
			genericFamilies[k] = "sys-serif"
		}
	}
	// Monospace (Courier New)
	loadFile("sys-mono", "/System/Library/Fonts/Supplemental/Courier New.ttf", 400, false)
	loadFile("sys-mono", "/System/Library/Fonts/Supplemental/Courier New Bold.ttf", 700, false)
	if len(builtin["sys-mono"]) > 0 {
		for _, k := range []string{"monospace", "ui-monospace", "courier", "courier new", "menlo", "monaco", "consolas"} {
			genericFamilies[k] = "sys-mono"
		}
	}
}
