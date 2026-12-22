package input

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Layout is what each key types. The simple ones map what a US keyboard
// would type to what this layout types on the same key: Dvorak and Colemak
// move the letters and punctuation, UK swaps " and @ and adds the ISO
// keys. The others give each key its characters. Ctrl and Caps Lock apply
// after the layout, so Ctrl-C is the key that types c in it.
type Layout struct {
	Name  string
	Label string // for people
	remap map[byte]byte
	iso   map[byte][2]byte // extra usages (0x32 non-US #, 0x64 non-US \): plain, shifted
	keys  map[byte][3]rune // plain, shifted, with Option; 0: nothing of its own
	dead  map[deadKey]bool // keys that put their accent on the next letter
}

type deadKey struct {
	usage byte
	level int
}

func newLayout(name, label, us, to string, iso map[byte][2]byte) *Layout {
	l := &Layout{Name: name, Label: label, remap: map[byte]byte{}, iso: iso}
	for i := 0; i < len(us); i++ {
		l.remap[us[i]] = to[i]
	}
	return l
}

// keyOrder is the usages of the typing keys, row by row from the top left,
// as the strings of newKeys list them: ` 1..0 - = q..p [ ] a..l ; ' \ and
// the ISO key beside the left Shift, z../.
var keyOrder = []byte{
	0x35, 0x1e, 0x1f, 0x20, 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x2d, 0x2e,
	0x14, 0x1a, 0x08, 0x15, 0x17, 0x1c, 0x18, 0x0c, 0x12, 0x13, 0x2f, 0x30,
	0x04, 0x16, 0x07, 0x09, 0x0a, 0x0b, 0x0d, 0x0e, 0x0f, 0x33, 0x34, 0x31,
	0x64, 0x1d, 0x1b, 0x06, 0x19, 0x05, 0x11, 0x10, 0x36, 0x37, 0x38,
}

// newKeys makes a layout from its keys in keyOrder. option holds pairs: a
// plain character of the layout, and what that key types with Option. dead
// and optDead are the accents that wait for a letter.
func newKeys(name, label, plain, shifted, option, dead, optDead string) *Layout {
	l := &Layout{Name: name, Label: label, keys: map[byte][3]rune{}, dead: map[deadKey]bool{}}
	p, s := []rune(plain), []rune(shifted)
	opt := map[rune]rune{}
	o := []rune(option)
	for i := 0; i+1 < len(o); i += 2 {
		opt[o[i]] = o[i+1]
	}
	for i, u := range keyOrder {
		k := [3]rune{p[i], s[i], opt[p[i]]}
		l.keys[u] = k
		for level, set := range []string{dead, dead, optDead} {
			if k[level] != 0 && strings.ContainsRune(set, k[level]) {
				l.dead[deadKey{u, level}] = true
			}
		}
	}
	l.keys[0x32] = l.keys[0x31] // the same key on an ISO keyboard
	if l.dead[deadKey{0x31, 0}] {
		l.dead[deadKey{0x32, 0}] = true
	}
	return l
}

const (
	usPlain   = "`1234567890-=qwertyuiop[]asdfghjkl;'\\\\zxcvbnm,./"
	usShifted = "~!@#$%^&*()_+QWERTYUIOP{}ASDFGHJKL:\"||ZXCVBNM<>?"
)

// Layouts are the built-in layouts by name. The Option characters are the
// Mac's where it has them.
var Layouts = map[string]*Layout{
	"us": {Name: "us", Label: "US"},
	"uk": newLayout("uk", "British", `"@`, `@"`, map[byte][2]byte{0x32: {'#', '~'}, 0x64: {'\\', '|'}}),
	"dvorak": newLayout("dvorak", "Dvorak",
		`qwertyuiop[]asdfghjkl;'zxcvbnm,./-=QWERTYUIOP{}ASDFGHJKL:"ZXCVBNM<>?_+`,
		`',.pyfgcrl/=aoeuidhtns-;qjkxbmwvz[]"<>PYFGCRL?+AOEUIDHTNS_:QJKXBMWVZ{}`, nil),
	"colemak": newLayout("colemak", "Colemak",
		`ertyuiopsdfgjkl;nERTYUIOPSDFGJKL:N`,
		`fpgjluy;rstdneiokFPGJLUY:RSTDNEIOK`, nil),
	"us-accents": newKeys("us-accents", "US with accents on Option", usPlain, usShifted,
		"`"+"`e´u¨i^n~cçsßaåoøqœ'æ2€3£6§8•1¡/¿-–;…", "", "`´¨^~"),
	"german": newKeys("german", "German",
		"^1234567890ß´"+"qwertzuiopü+"+"asdfghjklöä#"+"<yxcvbnm,.-",
		"°!\"§$%&/()=?`"+"QWERTZUIOPÜ*"+"ASDFGHJKLÖÄ'"+">YXCVBNM;:_",
		"l@e€5[6]7|8{9}ß\\n~-–", "^´`", ""),
	"french": newKeys("french", "French",
		"@&é\"'(§è!çà)-"+"azertyuiop^$"+"qsdfghjklmù`"+"<wxcvbn,;:=",
		"#1234567890°_"+"AZERTYUIOP¨*"+"QSDFGHJKLM%£"+">WXCVBN?./+",
		"({)}§[è]l|:\\n~$€oœ", "^¨", ""),
	"spanish": newKeys("spanish", "Spanish",
		"º1234567890'¡"+"qwertyuiop`+"+"asdfghjklñ´ç"+"<zxcvbnm,.-",
		"ª!\"·$%&/()=?¿"+"QWERTYUIOP^*"+"ASDFGHJKLÑ¨Ç"+">ZXCVBNM;:_",
		"º\\1|2@3#`[+]´{ç}e€n~", "`^´¨", ""),
}

// LayoutNames lists the built-in layouts.
func LayoutNames() []string {
	var n []string
	for k := range Layouts {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// accents are what a dead key makes of the next letter: pairs of the
// letter and the result.
var accents = map[rune]string{
	'`': "aàeèiìoòuùAÀEÈIÌOÒUÙ",
	'´': "aáeéiíoóuúyýcćnńsśzźAÁEÉIÍOÓUÚYÝCĆNŃSŚZŹ",
	'^': "aâeêiîoôuûAÂEÊIÎOÔUÛ",
	'¨': "aäeëiïoöuüyÿAÄEËIÏOÖUÜ",
	'~': "aãnñoõAÃNÑOÕ",
}

// compose puts the accent on what was typed after it. A space or the same
// accent again gives the accent itself, another letter follows it.
func compose(accent rune, typed string) string {
	r, n := utf8.DecodeRuneInString(typed)
	if n == len(typed) {
		pairs := []rune(accents[accent])
		for i := 0; i+1 < len(pairs); i += 2 {
			if pairs[i] == r {
				return string(pairs[i+1])
			}
		}
		if r == ' ' || r == accent {
			return string(accent)
		}
	}
	return string(accent) + typed
}

// translate is Translate in a layout. A dead key gives its accent and
// true.
func (l *Layout) translate(k, mods byte, caps bool) (out []byte, dead bool) {
	shift := mods&(ModLShift|ModRShift) != 0
	ctrl := mods&(ModLCtrl|ModRCtrl) != 0
	if c, ok := l.keys[k]; ok {
		level := 0
		if shift {
			level = 1
		}
		r := c[level]
		if mods&(ModLAlt|ModRAlt) != 0 && !ctrl && c[2] != 0 {
			level, r = 2, c[2]
		}
		switch {
		case ctrl && c[0] >= 'a' && c[0] <= 'z':
			return []byte{byte(c[0]) & 0x1f}, false
		case ctrl:
			return Translate(k, mods, false), false
		case l.dead[deadKey{k, level}]:
			return []byte(string(r)), true
		case caps && unicode.IsLetter(r) && level < 2:
			if unicode.IsLower(r) {
				r = unicode.ToUpper(r)
			} else {
				r = unicode.ToLower(r)
			}
		}
		return []byte(string(r)), false
	}
	if v, ok := l.iso[k]; ok {
		if shift {
			return []byte{v[1]}, false
		}
		return []byte{v[0]}, false
	}
	if (k < 0x04 || k > 0x38) || k == 0x28 || k == 0x29 || k == 0x2a || k == 0x2b || k == 0x2c {
		return Translate(k, mods, caps), false // arrows, enter, escape, backspace, tab, space
	}
	us := Translate(k, mods&^(ModLCtrl|ModRCtrl), false) // the US character, shift applied
	if len(us) != 1 {
		return us, false
	}
	c := us[0]
	if r, ok := l.remap[c]; ok {
		c = r
	}
	isLetter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	if ctrl && isLetter {
		return []byte{c & 0x1f}, false
	}
	if caps && isLetter {
		if c >= 'a' {
			c -= 'a' - 'A'
		} else {
			c += 'a' - 'A'
		}
	}
	return []byte{c}, false
}

// String describes a layout for listings.
func (l *Layout) String() string { return l.Name }
