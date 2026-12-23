//go:build windows

package skia

import (
	"os"
	"path/filepath"

	"golang.org/x/image/font/opentype"
)

func init() {
	// Load native Windows 11 TrueType system fonts when present (100% pure Go, CGO_ENABLED=0).
	// Falls back transparently to embedded Go fonts if any system path is unavailable.
	loadBuiltins()
	winDir := os.Getenv("WINDIR")
	if winDir == "" {
		winDir = `C:\Windows`
	}
	fontsDir := filepath.Join(winDir, "Fonts")
	loadFile := func(fam, name string, weight int, italic bool) {
		b, err := os.ReadFile(filepath.Join(fontsDir, name))
		if err != nil {
			return
		}
		f, err := opentype.Parse(b)
		if err != nil {
			return
		}
		builtin[fam] = append(builtin[fam], &fontFile{f: f, weight: weight, italic: italic})
	}
	at := func(name string) string { return filepath.Join(fontsDir, name) }
	addFallbacks(
		[2]string{at("seguisym.ttf"), ""},
		[2]string{at("YuGothR.ttc"), at("YuGothB.ttc")},
		[2]string{at("msgothic.ttc"), ""},
		[2]string{at("msyh.ttc"), at("msyhbd.ttc")},
		[2]string{at("malgun.ttf"), at("malgunbd.ttf")},
	)
	// Sans-serif (Segoe UI — Windows 11 native system font with broad Latin/Cyrillic/Greek/Arabic coverage)
	loadFile("sys-sans", "segoeui.ttf", 400, false)
	loadFile("sys-sans", "segoeuib.ttf", 700, false)
	loadFile("sys-sans", "segoeuii.ttf", 400, true)
	loadFile("sys-sans", "segoeuiz.ttf", 700, true)
	if len(builtin["sys-sans"]) > 0 {
		for _, k := range []string{"sans-serif", "system-ui", "ui-sans-serif", "-apple-system", "blinkmacsystemfont", "segoe ui"} {
			genericFamilies[k] = "sys-sans"
		}
	}
	// Arial (standard Windows web sans-serif)
	loadFile("sys-arial", "arial.ttf", 400, false)
	loadFile("sys-arial", "arialbd.ttf", 700, false)
	loadFile("sys-arial", "ariali.ttf", 400, true)
	loadFile("sys-arial", "arialbi.ttf", 700, true)
	if len(builtin["sys-arial"]) > 0 {
		for _, k := range []string{"arial", "helvetica", "helvetica neue"} {
			genericFamilies[k] = "sys-arial"
		}
	} else if len(builtin["sys-sans"]) > 0 {
		genericFamilies["arial"] = "sys-sans"
		genericFamilies["helvetica"] = "sys-sans"
	}
	// Verdana (used by Hacker News and classic web layouts)
	loadFile("sys-verdana", "verdana.ttf", 400, false)
	loadFile("sys-verdana", "verdanab.ttf", 700, false)
	loadFile("sys-verdana", "verdanai.ttf", 400, true)
	loadFile("sys-verdana", "verdanaz.ttf", 700, true)
	if len(builtin["sys-verdana"]) > 0 {
		for _, k := range []string{"verdana", "geneva"} {
			genericFamilies[k] = "sys-verdana"
		}
	}
	// Serif (Georgia)
	loadFile("sys-serif", "georgia.ttf", 400, false)
	loadFile("sys-serif", "georgiab.ttf", 700, false)
	loadFile("sys-serif", "georgiai.ttf", 400, true)
	loadFile("sys-serif", "georgiaz.ttf", 700, true)
	if len(builtin["sys-serif"]) > 0 {
		for _, k := range []string{"serif", "ui-serif", "georgia", "times", "times new roman"} {
			genericFamilies[k] = "sys-serif"
		}
	}
	// Monospace (Consolas)
	loadFile("sys-mono", "consola.ttf", 400, false)
	loadFile("sys-mono", "consolab.ttf", 700, false)
	loadFile("sys-mono", "consolai.ttf", 400, true)
	loadFile("sys-mono", "consolaz.ttf", 700, true)
	if len(builtin["sys-mono"]) > 0 {
		for _, k := range []string{"monospace", "ui-monospace", "consolas", "courier", "courier new", "menlo", "monaco"} {
			genericFamilies[k] = "sys-mono"
		}
	}
}
