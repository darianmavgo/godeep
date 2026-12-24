package css

import (
	_ "embed"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// Numerals are the ways to write numbers that a page has made with
// @counter-style. They come before those that every page has. Nil is none.
type Numerals struct{ own map[string]*numeral }

// numeral is a @counter-style rule.
type numeral struct {
	name    string
	system  string // cyclic, fixed, …, or extends
	base    string // that it extends
	first   int    // number of the first symbol of a fixed one
	symbols []string
	weights []int           // of an additive one
	set     map[string]bool // what the rule says
	minus   [2]string       // around a number below 0
	pad     int
	padding string
	prefix  string
	suffix  string
	ranges  [][2]int // none means what suits the system
	instead string   // for a number that it can't write
}

// fixedNumerals are names that a page can't give to one of its own.
var fixedNumerals = map[string]bool{"none": true, "decimal": true, "disc": true, "circle": true, "square": true, "disclosure-open": true, "disclosure-closed": true}

//go:embed numerals.txt
var numeralsText string

var knownNumerals = sync.OnceValue(func() map[string]*numeral {
	known := map[string]*numeral{}
	for _, line := range strings.Split(numeralsText, "\n")[1:] {
		name, body, ok := strings.Cut(strings.TrimSpace(line), " {")
		if !ok {
			continue
		}
		if n := parseNumeral(strings.TrimSuffix(body, "}"), strings.ToLower); n != nil {
			known[name] = n
		}
	}
	return known
})

// numeralName is the name of a counter style as the rules know it: any case
// will do for one that every page has.
func numeralName(s string) string {
	s = unescape(s)
	if low := strings.ToLower(s); low == "none" || knownNumerals()[low] != nil {
		return low
	}
	return s
}

// symbolsIn are the strings and words of s, without quotes and escapes.
func symbolsIn(s string) (out []string) {
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case isSpace(c):
			i++
		case c == '"' || c == '\'':
			end := i + 1
			for end < len(s) && s[end] != c {
				if s[end] == '\\' {
					end++
				}
				end++
			}
			end = min(end, len(s))
			out = append(out, unescape(s[i+1:end]))
			i = end + 1
		default:
			end := i
			for end < len(s) && !isSpace(s[end]) && s[end] != '"' && s[end] != '\'' {
				if s[end] == '\\' {
					end++
				}
				end++
			}
			end = min(end, len(s))
			out = append(out, unescape(s[i:end]))
			i = end
		}
	}
	return out
}

// parseNumeral reads the block of a @counter-style rule. It is nil for one
// that has not the symbols its system needs. name is how the names in it are read.
func parseNumeral(body string, name func(string) string) *numeral {
	n := &numeral{system: "symbolic", first: 1, set: map[string]bool{}, minus: [2]string{"-", ""}, suffix: ". ", instead: "decimal"}
	for _, d := range splitSemi(body) {
		k, v, _ := strings.Cut(d, ":")
		k = strings.ToLower(strings.TrimSpace(k))
		words := symbolsIn(v)
		if len(words) == 0 {
			continue
		}
		switch k {
		case "system":
			sys := strings.ToLower(words[0])
			switch {
			case sys == "extends" && len(words) == 2:
				n.base = name(words[1])
			case sys == "fixed" && len(words) == 2:
				first, err := strconv.Atoi(words[1])
				if err != nil {
					continue
				}
				n.first = first
			case len(words) != 1 || sys == "extends":
				continue
			}
			n.system = sys
		case "symbols":
			n.symbols = words
		case "additive-symbols":
			var symbols []string
			var weights []int
			for _, part := range splitTopCommas(v) {
				w := symbolsIn(part)
				if len(w) != 2 {
					return nil
				}
				by, err := strconv.Atoi(w[0])
				symbol := w[1]
				if err != nil {
					by, err = strconv.Atoi(w[1])
					symbol = w[0]
				}
				if err != nil || by < 0 || len(weights) > 0 && by >= weights[len(weights)-1] {
					return nil
				}
				symbols, weights = append(symbols, symbol), append(weights, by)
			}
			if n.weights = weights; n.system == "additive" || n.symbols == nil {
				n.symbols = symbols
			}
		case "negative":
			n.minus = [2]string{words[0], ""}
			if len(words) > 1 {
				n.minus[1] = words[1]
			}
		case "prefix":
			n.prefix = words[0]
		case "suffix":
			n.suffix = words[0]
		case "pad":
			if len(words) != 2 {
				continue
			}
			size, err := strconv.Atoi(words[0])
			n.padding = words[1]
			if err != nil {
				size, err = strconv.Atoi(words[1])
				n.padding = words[0]
			}
			if err != nil || size < 0 {
				continue
			}
			n.pad = size
		case "fallback":
			n.instead = name(words[0])
		case "range":
			var all [][2]int
			for _, part := range splitTopCommas(v) {
				w := symbolsIn(part)
				if len(w) != 2 {
					break
				}
				r := [2]int{math.MinInt, math.MaxInt}
				for i := range r {
					if at, err := strconv.Atoi(w[i]); err == nil {
						r[i] = at
					}
				}
				all = append(all, r)
			}
			n.ranges = all
		default:
			continue
		}
		n.set[k] = true
	}
	need := 1
	switch n.system {
	case "extends":
		if n.symbols != nil {
			return nil
		}
		return n
	case "alphabetic", "numeric":
		need = 2
	case "additive":
		if len(n.weights) == 0 {
			return nil
		}
	case "cyclic", "fixed", "symbolic":
	default:
		if strings.HasPrefix(n.system, "-internal-") {
			return n
		}
		return nil
	}
	if len(n.symbols) < need {
		return nil
	}
	return n
}

// find is the counter style name with what it extends filled in. decimal is
// what there is for one that isn't there.
func (all *Numerals) find(name string) *numeral { return all.extended(name, nil) }

func (all *Numerals) extended(name string, seen []string) *numeral {
	var n *numeral
	if all != nil {
		n = all.own[name]
	}
	if n == nil {
		n = knownNumerals()[name]
	}
	if n == nil || slices.Contains(seen, name) {
		return knownNumerals()["decimal"]
	}
	if n.system != "extends" {
		return n
	}
	out := *all.extended(n.base, append(seen, name))
	if n.set["negative"] {
		out.minus = n.minus
	}
	if n.set["prefix"] {
		out.prefix = n.prefix
	}
	if n.set["suffix"] {
		out.suffix = n.suffix
	}
	if n.set["pad"] {
		out.pad, out.padding = n.pad, n.padding
	}
	if n.set["fallback"] {
		out.instead = n.instead
	}
	if n.set["range"] {
		out.ranges = n.ranges
	}
	return &out
}

// Marker is v as the marker of a list item with the counter style name.
func (all *Numerals) Marker(v int, name string) string {
	n := all.find(name)
	return n.prefix + all.Text(v, name) + n.suffix
}

const longestNumeral = 120

// Text is v as the counter style name writes it.
func (all *Numerals) Text(v int, name string) string {
	for range 8 { // one that can't write it names another
		n := all.find(name)
		if n.in(v) && n.pad <= longestNumeral {
			if s, ok := n.digits(v); ok {
				before, after := "", ""
				if v < 0 && n.system != "cyclic" && n.system != "fixed" {
					before, after = n.minus[0], n.minus[1]
				}
				if room := n.pad - letters(before+s+after); room > 0 {
					before += strings.Repeat(n.padding, room)
				}
				return before + s + after
			}
		}
		name = n.instead
	}
	return strconv.Itoa(v)
}

// letters is how many letters s has, marks on them not counted.
func letters(s string) (n int) {
	for _, r := range s {
		if !unicode.Is(unicode.Mn, r) {
			n++
		}
	}
	return n
}

// in reports whether v is one that n is for.
func (n *numeral) in(v int) bool {
	for _, r := range n.ranges {
		if v >= r[0] && v <= r[1] {
			return true
		}
	}
	if len(n.ranges) > 0 {
		return false
	}
	switch n.system {
	case "symbolic", "alphabetic", "-internal-ethiopic-numeric":
		return v >= 1
	case "additive":
		return v >= 0
	}
	return true
}

// digits is v without a sign.
func (n *numeral) digits(v int) (string, bool) {
	size := len(n.symbols)
	u := max(v, -v)
	switch n.system {
	case "cyclic":
		return n.symbols[((v-1)%size+size)%size], true
	case "fixed":
		if at := v - n.first; at >= 0 && at < size {
			return n.symbols[at], true
		}
		return "", false
	case "symbolic":
		if times := (u + size - 1) / size; u > 0 && times <= longestNumeral {
			return strings.Repeat(n.symbols[(u-1)%size], times), true
		}
		return "", false
	case "alphabetic":
		s := ""
		for ; u > 0; u = (u - 1) / size {
			s = n.symbols[(u-1)%size] + s
		}
		return s, s != ""
	case "numeric":
		s := n.symbols[u%size]
		for u /= size; u > 0; u /= size {
			s = n.symbols[u%size] + s
		}
		return s, true
	case "additive":
		if last := size - 1; u == 0 {
			return n.symbols[last], n.weights[last] == 0
		}
		var s strings.Builder
		used := 0
		for i, by := range n.weights {
			if by == 0 || u == 0 {
				break
			}
			if used += u / by; used > longestNumeral {
				return "", false
			}
			s.WriteString(strings.Repeat(n.symbols[i], u/by))
			u %= by
		}
		return s.String(), u == 0
	case "-internal-hebrew":
		return hebrewNumeral(u), true
	case "-internal-lower-armenian", "-internal-upper-armenian":
		s := armenianNumeral(u/10000, "\u0302") + armenianNumeral(u%10000, "")
		if strings.Contains(n.system, "lower") {
			s = strings.ToLower(s)
		}
		return s, true
	case "-internal-ethiopic-numeric":
		return ethiopicNumeral(u), true
	}
	if set, ok := eastAsian[strings.TrimPrefix(n.system, "-internal-")]; ok {
		return set.write(u), true
	}
	return "", false
}

// hebrewNumeral adds up letters, thousands before a geresh.
func hebrewNumeral(v int) string {
	if v == 0 {
		return "אפס"
	}
	s := ""
	if v >= 1000 {
		s = hebrewNumeral(v/1000) + "׳"
		if v %= 1000; v == 0 {
			return s
		}
	}
	for ; v >= 400; v -= 400 {
		s += "ת"
	}
	if v >= 100 {
		s += string([]rune("קרש")[v/100-1])
		v %= 100
	}
	if v == 15 || v == 16 { // else it would be like a name of God
		s += "ט"
		v -= 9
	}
	if v >= 10 {
		s += string([]rune("יכלמנסעפצ")[v/10-1])
		v %= 10
	}
	if v > 0 {
		s += string([]rune("אבגדהוזחט")[v-1])
	}
	return s
}

// armenianNumeral writes v, which is less than 10000, with over on each letter.
func armenianNumeral(v int, over string) string {
	s := ""
	for i, letters := range [4]string{"ՌՍՎՏՐՑՒՓՔ", "ՃՄՅՆՇՈՉՊՋ", "ԺԻԼԽԾԿՀՁՂ", "ԱԲԳԴԵԶԷԸԹ"} {
		if d := v / [4]int{1000, 100, 10, 1}[i] % 10; d > 0 {
			s += string([]rune(letters)[d-1]) + over
		}
	}
	return s
}

// ethiopicNumeral writes v by the hundreds, as CSS Counter Styles 3 says.
func ethiopicNumeral(v int) string {
	if v == 1 {
		return "፩"
	}
	var parts []int // the last two digits first
	for ; v > 0; v /= 100 {
		parts = append(parts, v%100)
	}
	s := ""
	for i := len(parts) - 1; i >= 0; i-- {
		p := parts[i]
		if p != 0 && !(p == 1 && (i == len(parts)-1 || i%2 == 1)) {
			if p >= 10 {
				s += string([]rune("፲፳፴፵፶፷፸፹፺")[p/10-1])
			}
			if p%10 > 0 {
				s += string([]rune("፩፪፫፬፭፮፯፰፱")[p%10-1])
			}
		}
		switch {
		case i%2 == 1 && p != 0:
			s += "፻"
		case i%2 == 0 && i > 0:
			s += "፼"
		}
	}
	return s
}

// eastAsianNumeral is a way to write numbers in words of one character.
type eastAsianNumeral struct {
	digits   string // from 0 to 9
	places   string // ten, a hundred and a thousand
	groups   []string
	korean   bool // which leaves out zeros and parts the groups with spaces
	informal bool // which leaves out some ones
}

var eastAsian = map[string]eastAsianNumeral{
	"simp-chinese-informal": {"零一二三四五六七八九", "十百千", []string{"", "万", "亿", "万亿"}, false, true},
	"simp-chinese-formal":   {"零壹贰叁肆伍陆柒捌玖", "拾佰仟", []string{"", "万", "亿", "万亿"}, false, false},
	"trad-chinese-informal": {"零一二三四五六七八九", "十百千", []string{"", "萬", "億", "兆"}, false, true},
	"trad-chinese-formal":   {"零壹貳參肆伍陸柒捌玖", "拾佰仟", []string{"", "萬", "億", "兆"}, false, false},
	"korean-hangul-formal":  {"영일이삼사오육칠팔구", "십백천", []string{"", "만", "억", "조"}, true, false},
	"korean-hanja-informal": {"零一二三四五六七八九", "十百千", []string{"", "萬", "億", "兆"}, true, true},
	"korean-hanja-formal":   {"零壹貳參四五六七八九", "拾百仟", []string{"", "萬", "億", "兆"}, true, false},
}

func (e eastAsianNumeral) write(v int) string {
	digits, places := []rune(e.digits), []rune(e.places)
	if v == 0 {
		return string(digits[0])
	}
	var s strings.Builder
	begun, zero := false, false // zero: there is one since the last digit that shows
	for g := len(e.groups) - 1; g >= 0; g-- {
		group := v
		for range g {
			group /= 10000
		}
		if g < len(e.groups)-1 {
			group %= 10000
		}
		for i, by := range [4]int{1000, 100, 10, 1} {
			d := group / by % 10
			if d == 0 {
				zero = begun
				continue
			}
			if zero && !e.korean {
				s.WriteRune(digits[0])
			}
			begun, zero = true, false
			silent := e.informal && d == 1 && (!e.korean && group < 20 && by == 10 || e.korean && (by > 1 || g > 0))
			if !silent {
				s.WriteRune(digits[d])
			}
			if by > 1 {
				s.WriteRune(places[2-i])
			}
		}
		if group > 0 {
			zero = false
			if s.WriteString(e.groups[g]); e.korean && g > 0 {
				s.WriteByte(' ')
			}
		}
	}
	return strings.TrimSuffix(s.String(), " ")
}
