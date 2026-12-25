package main

import (
	"slices"
	"testing"
)

func TestWays(t *testing.T) {
	got := ways([]string{"1px", "var(--x)", "1px", " 2px "}, []string{"auto"})
	want := [][2]string{{"1px", "2px"}, {"2px", "auto"}, {"auto", "10px"}}
	if !slices.Equal(got[:3], want) {
		t.Errorf("%v, want %v first", got, want)
	}
	for i := 1; i < len(got); i++ {
		if got[i][0] != got[i-1][1] {
			t.Errorf("%v doesn't go on from %v", got[i], got[i-1])
		}
	}
}

func TestMotionKind(t *testing.T) {
	for want, g := range map[string]gap{
		"0no answer":    {Want: "a\nb", Got: ""},
		"1a transition": {Want: "a\nb", Got: "c\nc"},
		"2an animation": {Want: "a\nb", Got: "a\nc"},
	} {
		if got := motionKind(g); got != want {
			t.Errorf("%+v is %s, want %s", g, got, want)
		}
	}
}
