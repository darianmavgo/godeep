package css

import (
	"math"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/dom"
)

func motionStyle(t *testing.T, decls string) *Style {
	t.Helper()
	doc, err := dom.Parse(strings.NewReader(`<p id=a>x</p>`))
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	st := NewStyler(NewRuleSet(Parse("#a{"+decls+"}", OriginAuthor, &order)))
	st.Update(doc)
	return st.Styles[doc.ByID("a")]
}

func TestTransitionTiming(t *testing.T) {
	const ms = time.Millisecond
	for _, c := range []struct {
		css, prop       string
		duration, delay time.Duration
		ok              bool
	}{
		{"transition: transform .3s cubic-bezier(.4, 0, .2, 1)", "transform", 300 * ms, 0, true},
		{"transition: transform .3s cubic-bezier(.4, 0, .2, 1)", "opacity", 0, 0, false},
		{"transition: 200ms 50ms", "width", 200 * ms, 50 * ms, true},
		{"transition: all 1s, opacity 0s", "opacity", 0, 0, false},
		{"transition: opacity 0s 1s", "opacity", 0, time.Second, true},
		{"transition: none", "opacity", 0, 0, false},
		{"-webkit-transition: -webkit-transform 1s", "transform", time.Second, 0, true},
		{"transition-property: opacity, width; transition-duration: 1s, 2s", "width", 2 * time.Second, 0, true},
		{"transition-property: opacity, width, color; transition-duration: 1s, 2s", "color", time.Second, 0, true},
		{"transition: margin 1s", "margin-left", time.Second, 0, true},
		{"transition: border-color 1s", "border-top-color", time.Second, 0, true},
		{"transition: border-color 1s", "border-top-width", 0, 0, false},
		{"--t: 1s; transition: opacity var(--t)", "opacity", time.Second, 0, true},
		{"--t: opacity; transition-duration: 1s; transition-property: var(--t)", "width", 0, 0, false},
		{"transition: opacity 1s; transition: inherit", "opacity", 0, 0, false},
		{"transition: opacity 1s -1s", "opacity", time.Second, -time.Second, false},
	} {
		got, ok := motionStyle(t, c.css).Motion.Transition(c.prop)
		if ok != c.ok || ok && (got.Duration != c.duration || got.Delay != c.delay) {
			t.Errorf("%s: %s takes %v after %v (%v), want %v after %v (%v)", c.css, c.prop, got.Duration, got.Delay, ok, c.duration, c.delay, c.ok)
		}
	}
}

func TestAnimationTiming(t *testing.T) {
	const ms = time.Millisecond
	for css, want := range map[string]Animation{
		"animation: spin 1s linear infinite":                      {"spin", time.Second, 0, math.Inf(1)},
		"animation: 200ms ease-in 100ms 2.5 both Fade":            {"Fade", 200 * ms, 100 * ms, 2.5},
		"animation-name: a; animation-duration: 1s":               {"a", time.Second, 0, 1},
		"animation: a 1s paused":                                  {"a", time.Second, 0, math.Inf(1)},
		"-webkit-animation: a 1s; animation-iteration-count: 3":   {"a", time.Second, 0, 3},
		"--n: a; animation: var(--n) 1s; animation-delay: -500ms": {"a", time.Second, -500 * ms, 1},
	} {
		st := motionStyle(t, css)
		if st.Motion == nil || len(st.Motion.Animations) != 1 || st.Motion.Animations[0] != want {
			t.Errorf("%s gives %+v, want %+v", css, st.Motion, want)
		}
	}
	if m := motionStyle(t, "animation: none").Motion; m != nil {
		t.Errorf("animation: none gives %+v", m)
	}
}
