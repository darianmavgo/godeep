package css

import (
	"strings"
	"testing"
)

// Numbers as Chromium 149 writes them.
func TestNumerals(t *testing.T) {
	order := 0
	rules := Parse(`@counter-style X{system:symbolic;symbols:"*" "+";suffix:") "}
@counter-style x{system:extends upper-roman;prefix:"<";suffix:"> ";negative:"(" ")";range:-5 20;fallback:hebrew;pad:4 "."}
@counter-style loop{system:extends loop}
@counter-style far{system:fixed 3;symbols:a b;fallback:far}
@counter-style decimal{system:cyclic;symbols:z}
@counter-style bad{system:numeric;symbols:"0"}`, OriginAuthor, &order)
	all := NewRuleSet(rules).initial(nil).Numerals
	for kind, want := range map[string]map[int]string{
		"HEBREW":                {15: "טו", 1015: "א׳טו", 0: "אפס", -12: "-12"},
		"georgian":              {11: "ია", 10005: "ჵე", 99999: "99999"},
		"lower-armenian":        {12: "ժբ", 0: "0"},
		"ethiopic-numeric":      {1: "፩", 100: "፻", 10015: "፼፲፭"},
		"simp-chinese-informal": {0: "零", 11: "十一", 101: "一百零一", 110: "一百一十", 10005: "一万零五", 101234: "十万一千二百三十四", 100001000: "一亿零一千", -12: "负十二"},
		"trad-chinese-formal":   {2011: "貳仟零壹拾壹"},
		"korean-hanja-informal": {10015: "萬 十五", -12: "마이너스 十二"},
		"japanese-formal":       {110: "壱百壱拾", 10005: "一〇〇〇五"},
		"cjk-heavenly-stem":     {10: "癸", 11: "一一"},
		"decimal-leading-zero":  {5: "05", -5: "-5", 12: "12"},
		"upper-roman":           {2011: "MMXI", 5000: "5000"},
		"X":                     {5: "***", 0: "0"},
		"x":                     {5: "...V", 20: "..XX", 101: "קא"},
		"loop":                  {7: "7"},
		"far":                   {4: "b", 9: "9"},
		"decimal":               {4: "4"},
		"bad":                   {4: "4"},
	} {
		for v, text := range want {
			if got := all.Text(v, numeralName(kind)); got != text {
				t.Errorf("%s %d: %q, want %q", kind, v, got, text)
			}
		}
	}
	if got := strings.Join([]string{all.Marker(4, "x"), all.Marker(3, "cjk-decimal"), (*Numerals)(nil).Marker(3, "lower-alpha")}, "|"); got != "<..IV> |三、|c. " {
		t.Errorf("markers %q", got)
	}
}
