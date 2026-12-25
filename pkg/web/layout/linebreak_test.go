package layout

import (
	"strings"
	"testing"
)

func TestLineBreaks(t *testing.T) {
	for _, c := range []struct {
		in, want string
		by       lineRules
	}{
		{"plain", "plain", lineRules{}},
		{"well-known", "well-|known", lineRules{}},
		{"330-331", "330-|331", lineRules{}},
		{"-5", "-5", lineRules{}},
		{"中文字。中", "中|文|字。|中", lineRules{}},
		{"「中」文", "「中」|文", lineRules{}},
		{"中ゃ中", "中|ゃ|中", lineRules{}},
		{"中ゃ中", "中ゃ|中", lineRules{how: "strict"}},
		{"中々中", "中々|中", lineRules{}},
		{"中々中", "中|々|中", lineRules{how: "loose"}},
		{"中〜中", "中〜|中", lineRules{}},
		{"中〜中", "中|〜|中", lineRules{lang: "zh"}},
		{"中文한국어", "中文한국어", lineRules{keepAll: true}},
		{"中文、한국어", "中文、|한국어", lineRules{keepAll: true}},
		{"中“文”字", "中|“文”|字", lineRules{}},
		{"é–b", "é–|b", lineRules{}},
		{"été", "été", lineRules{}},
		{"a\u00a0b", "a\u00a0b", lineRules{}},
	} {
		var parts []string
		splitWord(c.in, c.by, func(p string, _, _ bool) { parts = append(parts, p) })
		if got := strings.Join(parts, "|"); got != c.want {
			t.Errorf("%s with %+v breaks as %s, want %s", c.in, c.by, got, c.want)
		}
	}
}
