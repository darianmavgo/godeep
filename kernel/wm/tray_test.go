package wm

import "testing"

func text8(s string) int { return len(s) * 8 }

func TestFitText(t *testing.T) {
	if got := fitText("hello", 40, text8); got != "hello" {
		t.Fatalf("short %q", got)
	}
	if got := fitText("hello", 4*8, text8); got != "h..." {
		t.Fatalf("cut %q", got)
	}
	if got := fitText("hello", 0, text8); got != "" {
		t.Fatalf("narrow %q", got)
	}
}
