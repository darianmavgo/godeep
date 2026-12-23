package words

import (
	"strings"
	"testing"
)

func TestSplit(t *testing.T) {
	for _, want := range []string{
		"国务院|关于",
		"土地|房屋|管理|条例",
		"東京|都|に|住|んで|いる",
		"コンピューター|を|使う",
		"สวัสดี|ครับ",
		"ภาษา|ไทย|ง่าย|มาก",
		"ຂ້ອຍ|ຮັກ|ເຈົ້າ",
	} {
		s := []rune(strings.ReplaceAll(want, "|", ""))
		var l []string
		at := 0
		for _, end := range Split(s, Of(s[0])) {
			l = append(l, string(s[at:end]))
			at = end
		}
		if got := strings.Join(l, "|"); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}

func BenchmarkSplit(b *testing.B) {
	s := []rune(strings.Repeat("中华人民共和国国务院关于土地房屋管理条例", 10))
	for b.Loop() {
		Split(s, CJ)
	}
}
