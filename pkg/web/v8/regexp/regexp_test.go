package regexp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"godeep/pkg/web/v8/value"
)

func match(t *testing.T, pat, flags, s string) string {
	t.Helper()
	f, _ := ParseFlags(flags)
	p, err := Compile(pat, f)
	if err != nil {
		return "error: " + err.Error()
	}
	in := NewInput(value.FromString(s))
	c, err := p.Exec(context.Background(), in, 0)
	if err != nil {
		return "error: " + err.Error()
	}
	if c == nil {
		return "null"
	}
	var l []string
	for i := 0; i < len(c); i += 2 {
		if c[i] < 0 || c[i+1] < 0 {
			l = append(l, "undefined")
		} else {
			l = append(l, in.Slice(int(c[i]), int(c[i+1])))
		}
	}
	return fmt.Sprint(c[0]) + ":" + strings.Join(l, ",")
}

func TestMatch(t *testing.T) {
	for _, c := range []struct{ pat, flags, in, want string }{
		{"abc", "", "xxabcx", "2:abc"},
		{"a|ab", "", "abc", "0:a"},
		{"((a)|(ab))((c)|(bc))", "", "abc", "0:abc,a,a,undefined,bc,undefined,bc"},
		{"a[a-z]{2,4}", "", "abcdefghi", "0:abcde"},
		{"a[a-z]{2,4}?", "", "abcdefghi", "0:abc"},
		{"(aa|aabaac|ba|b|c)*", "", "aabaac", "0:aaba,ba"},
		{"(z)((a+)?(b+)?(c))*", "", "zaacbbbcac", "0:zaacbbbcac,z,ac,a,undefined,c"},
		{"(a*)*", "", "b", "0:,undefined"},
		{"(?=(a+))", "", "baaabac", "1:,aaa"},
		{"(?=(a+))a*b\\1", "", "baaabac", "3:aba,a"},
		{"(.*?)a(?!(a+)b\\2c)\\2(.*)", "", "baaabaac", "0:baaabaac,ba,undefined,abaac"},
		{"(?:a*)+", "", "", "0:"},
		{"(a*)+", "", "b", "0:,"},
		{"(?:a|())+", "", "ab", "0:a,undefined"},
		{"(?<=\\$)\\d+(\\.\\d*)?", "", "$10.53", "1:10.53,.53"},
		{"(?<!\\$)\\d+(?:\\.\\d*)", "", "$10.53", "2:0.53"},
		{"(?<=(\\d+)(\\d+))$", "", "1053", "4:,1,053"},
		{"(?<=\\1(a))aa", "", "aaaa", "2:aa,a"},
		{"(?<year>\\d{4})-\\k<year>", "", "2020-2020", "0:2020-2020,2020"},
		{"\\k<a>", "", "k<a>", "0:k<a>"},
		{"[^]", "", "\n", "0:\n"},
		{"[]", "", "a", "null"},
		{"\\u{1F600}", "u", "a😀", "1:😀"},
		{"^.$", "u", "😀", "0:😀"},
		{"^.$", "", "😀", "null"},
		{"\\bfoo\\b", "i", "a FOO b", "2:FOO"},
		{"[^a]", "i", "Ab", "1:b"},
		{"\u212a", "iu", "k", "0:k"},
		{"\u212a", "i", "k", "null"},
		{"ß", "i", "SS", "null"},
		{"\\p{Lu}+", "u", "abCDé", "2:CD"},
		{"\\p{Script=Greek}", "u", "aβ", "1:β"},
		{"[\\p{L}--[a-z]]", "v", "abC", "2:C"},
		{"[\\q{abc|d}]+", "v", "xabcd", "1:abcd"},
		{"^\\p{RGI_Emoji}$", "v", "👨‍👩‍👧", "0:👨‍👩‍👧"},
		{"(?i:a)b", "", "Ab", "0:Ab"},
		{"(?i:a)b", "", "AB", "null"},
		{"a{,2}", "", "a{,2}", "0:a{,2}"},
		{"\\1(a)", "", "aa", "0:a,a"},
		{"\\07", "", "\a", "0:\a"},
		{"[\\w-a]", "", "-", "0:-"},
		{"(?:ab){2,3}", "", "abababab", "0:ababab"},
		{"(?:ab){2,3}?c", "", "ababababc", "2:abababc"},
		{"(?:){1000000000}x", "", "x", "0:x"},
		{"\"(?:[^\"\\\\]|\\\\.)*\"", "", `say "a\"b" now`, `4:"a\"b"`},
		{"(?:(?<n>a)|(?<n>b))\\k<n>", "", "bb", "0:bb,undefined,b"},
		{"(x)?y", "", "y", "0:y,undefined"},
		{"^a", "m", "b\na", "2:a"},
		{"a.c", "s", "a\nc", "0:a\nc"},
		{"(", "", "", "error: Unterminated group"},
		{")", "", "", "error: Unmatched ')'"},
		{"*", "", "", "error: Nothing to repeat"},
		{"[b-a]", "", "", "error: Range out of order in character class"},
		{"a{2,1}", "", "", "error: numbers out of order in {} quantifier"},
		{"\\u{110000}", "u", "", "error: Invalid Unicode escape"},
		{"(?<a>x)(?<a>y)", "", "", "error: Duplicate capture group name"},
	} {
		if got := match(t, c.pat, c.flags, c.in); got != c.want {
			t.Errorf("/%s/%s on %q: got %q, want %q", c.pat, c.flags, c.in, got, c.want)
		}
	}
}

func TestUnicodeIgnoreCase(t *testing.T) {
	for _, c := range []struct{ pat, flags, in, want string }{
		{`[\u00e5]`, "i", "\u212b", "null"},
		{`[\u212b]`, "i", "\u00e5", "null"},
		{`\u00e5`, "ui", "\u212b", "0:\u212b"},
		{`\u00e5`, "ui", "\u00c5", "0:\u00c5"},
		{`\u212b`, "ui", "\u00e5", "0:\u00e5"},
		{`\u{10400}`, "i", "\U00010428", "null"},
		{`\u{10400}`, "ui", "\U00010428", "0:\U00010428"},
		{`[\u{10428}]`, "ui", "\U00010400", "0:\U00010400"},
		{`[\uff40-\u{10428}]+`, "ui", "\uff21\U00010400abc", "0:\uff21\U00010400"},
		{`[^\uff40-\u{10428}]+`, "ui", "\uff21\U00010400abc\uff23", "3:abc"},
		{`[\u24d5-\uff33]+`, "ui", "\uff54\uff53\u24bb\u24ba", "1:\uff53\u24bb"},
		{`\u00df`, "ui", "SS", "null"},
		{`\u1f8d`, "ui", "\u1f85", "0:\u1f85"},
		{`\u1f6b`, "ui", "\u1f63", "0:\u1f63"},
		{`(.)\1\1`, "ui", "\u00e5\u212b\u00c5", "0:\u00e5\u212b\u00c5,\u00e5"},
		{`^\u017F`, "ui", "s", "0:s"},
		{`^a[\u017F]`, "ui", "as", "0:as"},
		{"\u212a", "iu", "k", "0:k"},
		{"\u212a", "i", "k", "null"},
	} {
		if got := match(t, c.pat, c.flags, c.in); got != c.want {
			t.Errorf("/%s/%s on %q: got %q, want %q", c.pat, c.flags, c.in, got, c.want)
		}
	}
}

func TestCancel(t *testing.T) {
	p, err := Compile("(?:(x+)+)+y", Flags{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Exec(ctx, NewInput(value.FromString(strings.Repeat("x", 40))), 0); err != context.Canceled {
		t.Fatalf("got %v", err)
	}
}
