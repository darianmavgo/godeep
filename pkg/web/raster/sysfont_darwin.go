package skia

import "os"

const windowsMetrics = false

// The fonts of macOS, and what Chrome takes for the names that aren't fonts.
// Arial stands in for Helvetica and San Francisco, which it is as wide as and
// nearly as wide as.
func init() {
	const dir = "/System/Library/Fonts/"
	const more = dir + "Supplemental/"
	addFallbacks(
		[2]string{dir + "Apple Symbols.ttf", ""},
		[2]string{dir + "ヒラギノ角ゴシック W3.ttc", dir + "ヒラギノ角ゴシック W6.ttc"},
		[2]string{dir + "Hiragino Sans GB.ttc", ""},
		[2]string{dir + "AppleSDGothicNeo.ttc", ""},
		[2]string{dir + "GeezaPro.ttc", ""},
		[2]string{dir + "Thonburi.ttc", ""},
		[2]string{dir + "Kohinoor.ttc", ""},
	)
	emojiFont = &fallback{load: func(bool) ([]byte, error) { return os.ReadFile(dir + "Apple Color Emoji.ttc") }}
	for name, file := range map[string]string{
		"arial": "Arial", "comic sans ms": "Comic Sans MS", "courier new": "Courier New", "georgia": "Georgia",
		"times new roman": "Times New Roman", "trebuchet ms": "Trebuchet MS", "verdana": "Verdana",
	} {
		families[name] = installed(more+file, ".ttf", " Bold.ttf", " Italic.ttf", " Bold Italic.ttf")
	}
	families["tahoma"] = installed(more+"Tahoma", ".ttf", " Bold.ttf")
	families["arial black"] = installed(more, "Arial Black.ttf")
	families["impact"] = installed(more, "Impact.ttf")
	families["menlo"] = &fontFamily{}
	for i := range 4 {
		families["menlo"].fonts = append(families["menlo"].fonts, &fontFile{weight: 400 + i%2*300, italic: i >= 2, path: dir + "Menlo.ttc", face: i})
	}
	genericFamilies = map[string]string{
		"serif": "times new roman", "sans-serif": "arial", "monospace": "menlo", "ui-monospace": "menlo",
		"system-ui": "arial", "ui-sans-serif": "arial", "-apple-system": "arial", "blinkmacsystemfont": "arial",
		"cursive": "comic sans ms", "fantasy": "impact", "ui-serif": "times new roman",
		"helvetica": "arial", "helvetica neue": "arial", "geneva": "verdana", "times": "times new roman",
		"courier": "courier new", "monaco": "menlo",
	}
}
