package skia

import (
	"bytes"
	"encoding/binary"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/go-text/typesetting/font/opentype"
)

// LocalFont is the file of the installed font whose full name or PostScript name is
// name, as in src: local(Arial Bold), or nil if there is none. Fonts that share a file
// with others aren't found, except the first of them.
func LocalFont(name string) []byte {
	name = strings.TrimSpace(name)
	short := plainName(name)
	if short == "" {
		return nil
	}
	for family := range families {
		if !strings.HasPrefix(short, plainName(family)) {
			continue
		}
		for _, f := range variants(family) {
			if f.path == "" || f.face != 0 || f.open() == nil || f.file == nil { // only what the system brought
				continue
			}
			for _, own := range fullNames(f.file.raw) {
				if strings.EqualFold(own, name) {
					return f.file.raw
				}
			}
		}
	}
	return nil
}

// plainName is name in small letters without spaces and signs.
func plainName(name string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
}

// fullNames are the full names, in all languages, and the PostScript names in a font's file.
func fullNames(raw []byte) (names []string) {
	defer func() { _ = recover() }() // the file may be damaged
	files, err := opentype.NewLoaders(bytes.NewReader(raw))
	if err != nil || len(files) == 0 {
		return nil
	}
	b, err := files[0].RawTable(opentype.MustNewTag("name"))
	if err != nil {
		return nil
	}
	if len(b) < 6 {
		return nil
	}
	text := b[binary.BigEndian.Uint16(b[4:]):]
	for i := range int(binary.BigEndian.Uint16(b[2:])) {
		r := b[6+12*i:][:12]
		at := func(k int) int { return int(binary.BigEndian.Uint16(r[2*k:])) }
		if at(3) != 4 && at(3) != 6 {
			continue
		}
		name := text[at(5):][:at(4)]
		if at(0) == 1 { // of old Macs
			names = append(names, string(name))
			continue
		}
		var u []uint16
		for ; len(name) > 1; name = name[2:] {
			u = append(u, binary.BigEndian.Uint16(name))
		}
		names = append(names, string(utf16.Decode(u)))
	}
	return names
}

// MarkLocal says that font n is an installed one, not one that the page brought.
func (fs *Fonts) MarkLocal(n int) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if n >= 0 && n < len(fs.web) {
		fs.web[n].local = true
	}
}
