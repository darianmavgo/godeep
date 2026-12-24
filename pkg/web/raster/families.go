package skia

import (
	"encoding/binary"
	"os"
	"strings"
	"sync"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/gomonobolditalic"
	"golang.org/x/image/font/gofont/gomonoitalic"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
)

// fontFile is one font of a family. It is read when text first needs it.
type fontFile struct {
	weight int
	italic bool
	path   string // of the file, or
	data   []byte // what is in it
	face   int    // which font of a collection

	once  sync.Once
	font  *opentype.Font // nil if it can't be read
	file  *fontData
	lines *lineMetrics
}

// lineMetrics are the heights of a line in parts of the font size, where they
// aren't what the font library says.
type lineMetrics struct {
	ascent, descent, gap float64
	widest               float64 // room for any letter
	over                 float64 // of the em box, how much is above the baseline; 0 isn't known
}

func (ff *fontFile) open() *opentype.Font {
	ff.once.Do(func() {
		b := ff.data
		if b == nil {
			var err error
			if b, err = os.ReadFile(ff.path); err != nil {
				return
			}
		}
		c, err := opentype.ParseCollection(b) // also takes a single font
		if err != nil {
			return
		}
		ff.file = &fontData{raw: b, index: ff.face}
		if ff.font, err = c.Font(ff.face); err == nil && ff.path != "" && windowsMetrics {
			ff.lines = readLineMetrics(b)
		}
	})
	return ff.font
}

type fontFamily struct {
	once  sync.Once
	fonts []*fontFile
}

var (
	// families are the fonts there may be, by name in lower case. Only the
	// init functions of this package change it and genericFamilies.
	families = map[string]*fontFamily{
		"go":      embedded(goregular.TTF, gobold.TTF, goitalic.TTF, gobolditalic.TTF),
		"go mono": embedded(gomono.TTF, gomonobold.TTF, gomonoitalic.TTF, gomonobolditalic.TTF),
	}
	// genericFamilies are the families that other names stand for.
	genericFamilies = map[string]string{
		"serif": "go", "sans-serif": "go", "system-ui": "go", "monospace": "go mono",
	}
)

// embedded is a family of the regular, bold, italic and bold italic fonts.
func embedded(ttf ...[]byte) *fontFamily {
	fam := &fontFamily{}
	for i, b := range ttf {
		fam.fonts = append(fam.fonts, &fontFile{weight: 400 + i%2*300, italic: i >= 2, data: b})
	}
	return fam
}

// installed is a family of the files, in dir, of the regular, bold, italic
// and bold italic fonts; "" for none. Those that aren't there don't count.
func installed(dir string, names ...string) *fontFamily {
	fam := &fontFamily{}
	for i, name := range names {
		if name != "" {
			fam.fonts = append(fam.fonts, &fontFile{weight: 400 + i%2*300, italic: i >= 2, path: dir + name})
		}
	}
	return fam
}

// variants are the fonts of a family, nil if it isn't here.
func variants(name string) []*fontFile {
	fam := families[name]
	if fam == nil {
		return nil
	}
	fam.once.Do(func() {
		var have []*fontFile
		for _, ff := range fam.fonts {
			if ff.path != "" {
				if _, err := os.Stat(ff.path); err != nil {
					continue
				}
			}
			have = append(have, ff)
		}
		fam.fonts = have
	})
	return fam.fonts
}

// findFamily is the family that a name in lower case stands for here.
func findFamily(name string) (string, bool) {
	if fam := genericFamilies[name]; fam != "" && len(variants(fam)) > 0 {
		return fam, true
	}
	return name, len(variants(name)) > 0
}

// resolveFontFamily is the first family of a CSS list that is here, or else
// the one Chrome has for that, the standard serif font.
func resolveFontFamily(list string) string {
	for _, part := range strings.Split(list, ",") {
		if name := strings.ToLower(strings.Trim(strings.TrimSpace(part), `"' `)); name != "" {
			if fam, ok := findFamily(name); ok {
				return fam
			}
		}
	}
	if fam, ok := findFamily("serif"); ok {
		return fam
	}
	return "go"
}

// readLineMetrics finds the heights of a line as DirectWrite does, which
// Chrome uses on Windows: by the OS/2 table, and the gap that hhea has more.
func readLineMetrics(b []byte) *lineMetrics {
	u16 := func(at int) float64 { return float64(binary.BigEndian.Uint16(b[at:])) }
	i16 := func(at int) float64 { return float64(int16(binary.BigEndian.Uint16(b[at:]))) }
	if len(b) < 16 {
		return nil
	}
	dir := 0
	if string(b[:4]) == "ttcf" {
		if dir = int(binary.BigEndian.Uint32(b[12:])); dir+12 > len(b) {
			return nil
		}
	}
	table := func(tag string, size int) int {
		for i := range int(u16(dir + 4)) {
			rec := dir + 12 + 16*i
			if rec+16 > len(b) {
				return -1
			}
			if string(b[rec:rec+4]) == tag {
				if at := int(binary.BigEndian.Uint32(b[rec+8:])); at+size <= len(b) {
					return at
				}
			}
		}
		return -1
	}
	head, hhea, os2 := table("head", 54), table("hhea", 36), table("OS/2", 78)
	if head < 0 || hhea < 0 || os2 < 0 {
		return nil
	}
	em := u16(head + 18)
	if em == 0 {
		return nil
	}
	widest := (i16(head+40) - i16(head+36)) / em
	over := 0.0
	if up, down := i16(os2+68), -i16(os2+70); up > 0 && down >= 0 {
		over = up / (up + down)
	}
	const useTypo = 1 << 7
	if int(u16(os2+62))&useTypo != 0 {
		return &lineMetrics{i16(os2+68) / em, -i16(os2+70) / em, max(i16(os2+72), 0) / em, widest, over}
	}
	up, down := u16(os2+74), u16(os2+76)
	if up+down == 0 {
		return nil
	}
	gap := i16(hhea+8) - (up + down - i16(hhea+4) + i16(hhea+6))
	return &lineMetrics{up / em, down / em, max(gap, 0) / em, widest, over}
}
