package js

import "testing"

func TestBase64(t *testing.T) {
	const bad = "bad"
	run := func(f func(string) (string, bool), s string) string {
		if r, ok := f(s); ok {
			return r
		}
		return bad
	}
	// What Chrome answers.
	for in, want := range map[string]string{
		"": "", "YQ==": "a", "YQ=": bad, "YQ": "a", "Y": bad, "YWI": "ab", " Y W J j\n": "abc", "_-__": bad,
		"YQ===": bad, "=": bad, "====": bad, "ab=c": bad, "/4AAeg==": "\u00ff\u0080\x00z", "YR==": "a", "a\u00a0bc": bad,
	} {
		if got := run(atob, in); got != want {
			t.Errorf("atob(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"": "", "a": "YQ==", "abc": "YWJj", "\u00ff\u0080\x00z": "/4AAeg==", "\u0100": bad, "\U0001F600": bad, "\xed\xa0\x80": bad,
	} {
		if got := run(btoa, in); got != want {
			t.Errorf("btoa(%q) = %q, want %q", in, got, want)
		}
	}
}
