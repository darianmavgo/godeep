package content

import (
	"os"
	"strings"
	"testing"
)

// TestRegisteredProperties declares, registers and moves custom properties with
// types. testdata/registered/page.txt is what Chromium 162 says of the page.
func TestRegisteredProperties(t *testing.T) {
	page, err := os.ReadFile("testdata/registered/page.html")
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile("testdata/registered/page.txt")
	if err != nil {
		t.Fatal(err)
	}
	p := scripted(t, string(page))
	p.ShowMotion()
	p.Tick()
	if _, err := p.EvalV8(t.Context(), "last()"); err != nil {
		t.Fatal(err)
	}
	got := strings.Split(p.Doc.ByID("o").TextContent(), "\n")
	want := strings.Split(strings.TrimRight(strings.ReplaceAll(string(text), "\r", ""), "\n"), "\n")
	if len(want) < 100 || len(got) != len(want) {
		t.Fatalf("%d lines, Chromium has %d", len(got), len(want))
	}
	for i := range want {
		if strings.TrimRight(got[i], "\r") != want[i] {
			t.Errorf("%s\n\tChromium: %s", got[i], want[i])
		}
	}
}

// A CSS animation under way takes a new delay and duration, and a transition
// ends when transition-property no longer has its property.
func TestMotionTakesNewTimes(t *testing.T) {
	p := scripted(t, `<!doctype html><style>@keyframes k { from { opacity: 0 } to { opacity: 1 } }</style><div id=a></div>`)
	p.ShowMotion()
	for _, c := range [][2]string{
		{`a.style.animation = "k 10s linear paused"; a.style.animationDelay = "-2.5s"; getComputedStyle(a).opacity`, "0.25"},
		{`a.style.animationDelay = "-7.5s"; getComputedStyle(a).opacity`, "0.75"},
		{`a.style.animationDuration = "30s"; getComputedStyle(a).opacity`, "0.25"},
		{`a.style.animation = "none"; getComputedStyle(a).opacity; a.style.transition = "opacity 10s"; getComputedStyle(a).opacity; a.style.opacity = 0;
			getComputedStyle(a).opacity + " " + a.getAnimations().length`, "1 1"},
		{`a.style.transitionProperty = "left"; getComputedStyle(a).opacity + " " + a.getAnimations().length`, "0 0"},
	} {
		got, err := p.EvalV8(t.Context(), c[0])
		if err != nil || got != c[1] {
			t.Errorf("%s\n\tgives %v %v, want %s", c[0], got, err, c[1])
		}
	}
}
