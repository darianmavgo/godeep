package layout

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-text/typesetting/segmenter"

	"godeep/pkg/web/dom"
)

// lineRules are what lines may break by: line-break is "" for auto, and lang
// is ja or zh if the text is in that language.
type lineRules struct {
	keepAll bool
	how     string
	lang    string
}

// eastAsian is ja or zh if what is in n is Japanese or Chinese.
func eastAsian(n *dom.Node) string {
	for ; n != nil; n = n.Up() {
		if n.Type == dom.TypeElement && n.HasAttr("lang") {
			switch lang, _, _ := strings.Cut(strings.ToLower(n.Get("lang")), "-"); lang {
			case "ja", "zh":
				return lang
			}
			return ""
		}
	}
	return ""
}

// What less strict rules let begin a line, as ICU's line_loose.txt,
// line_normal_cj.txt and line_loose_cj.txt have it.
const (
	looseStarts     = "々〻ゝゞヽヾ"
	normalStartsCJ  = "〜゠"
	looseStartsCJ   = "〜゠々〻ゝゞヽヾ‼⁇⁈⁉・：；･！？°‰′″‵℃℉﹪％￠"
	loosePrefixesCJ = "¤±€№﹩＄￡￥￦"
)

// lineBreaks returns the places in s, a text without spaces, where a line can
// end by the rules of Unicode (UAX #14) with ICU's changes to them.
func lineBreaks(s string, by lineRules) map[int]bool {
	text := []rune(s)
	cj := by.lang != "" && by.how != "strict" && (by.lang == "zh" || by.how != "")
	for i, r := range text {
		if r < 0x80 {
			continue
		}
		switch {
		case by.how != "strict" && smallKana(r),
			by.how == "loose" && !cj && strings.ContainsRune(looseStarts, r),
			by.how == "loose" && cj && (strings.ContainsRune(looseStartsCJ, r) || strings.ContainsRune(loosePrefixesCJ, r)),
			cj && strings.ContainsRune(normalStartsCJ, r):
			text[i] = '一'
		case strings.ContainsRune("“‘«‹", r):
			if cj && r == '“' || i > 0 && i < len(text)-1 && isWide(text[i-1]) && isWide(text[i+1]) {
				text[i] = '「'
			}
		case strings.ContainsRune("”’»›", r):
			if cj && r == '”' || i > 0 && i < len(text)-1 && isWide(text[i-1]) && isWide(text[i+1]) {
				text[i] = '」'
			}
		}
	}
	var seg segmenter.Segmenter
	seg.Init(text)
	ends := map[int]bool{}
	at, chars := 0, 0
	for it := seg.LineIterator(); it.Next(); {
		for next := it.Line().Offset; chars < next; chars++ {
			_, size := utf8.DecodeRuneInString(s[at:])
			at += size
		}
		ends[at] = true
	}
	return ends
}

// smallKana reports whether r is one of the characters that only strict rules
// keep from the start of a line, Unicode's class CJ.
func smallKana(r rune) bool {
	return strings.ContainsRune("ぁぃぅぇぉっゃゅょゎゕゖァィゥェォッャュョヮヵヶー", r) ||
		r >= 0x31f0 && r <= 0x31ff || r >= 0xff67 && r <= 0xff70 || r == 0x1b132 || r >= 0x1b150 && r <= 0x1b167
}

// keptTogether reports whether word-break: keep-all is against a break
// between a and b: both are letters or numbers.
func keptTogether(a, b rune) bool {
	return (unicode.IsLetter(a) || unicode.IsNumber(a) || unicode.IsMark(a)) && (unicode.IsLetter(b) || unicode.IsNumber(b))
}
