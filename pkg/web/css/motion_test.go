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
		"animation: spin 1s linear infinite":                      {Name: "spin", Duration: time.Second, Count: math.Inf(1), Ease: Ease{kind: easeLinear}},
		"animation: 200ms step-end 100ms 2.5 both Fade":           {Name: "Fade", Duration: 200 * ms, Delay: 100 * ms, Count: 2.5, Ease: Ease{kind: easeSteps, x1: 1, x2: 1}, Before: true, After: true},
		"animation-name: a; animation-duration: 1s":               {Name: "a", Duration: time.Second, Count: 1},
		"animation: a 1s paused alternate-reverse":                {Name: "a", Duration: time.Second, Count: 1, Paused: true, Reverse: true, Alternate: true},
		"-webkit-animation: a 1s; animation-iteration-count: 3":   {Name: "a", Duration: time.Second, Count: 3},
		"--n: a; animation: var(--n) 1s; animation-delay: -500ms": {Name: "a", Duration: time.Second, Delay: -500 * ms, Count: 1},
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

func TestEase(t *testing.T) {
	for text, want := range map[string][3]float64{ // at 0.25, 0.5 and 0.75, as Chrome has them
		"ease": {0.4085, 0.8024, 0.9605}, "linear": {0.25, 0.5, 0.75}, "ease-in": {0.0935, 0.3154, 0.6219}, "ease-out": {0.3781, 0.6846, 0.9065},
		"cubic-bezier(.4, 0, .2, 1)": {0.2368, 0.7756, 0.9603}, "steps(4)": {0.25, 0.5, 0.75}, "steps(2, start)": {0.5, 1, 1}, "steps(3, jump-none)": {0, 0.5, 1}, "step-start": {1, 1, 1},
	} {
		e, ok := parseEase(text)
		if !ok {
			t.Errorf("%s isn't understood", text)
		}
		for i, x := range []float64{0.25, 0.5, 0.75} {
			if got := e.At(x); math.Abs(got-want[i]) > 0.002 {
				t.Errorf("%s at %v is %.4f, want %.4f", text, x, got, want[i])
			}
		}
		if text[0] != 's' && (e.At(0) != 0 || e.At(1) != 1) {
			t.Errorf("%s goes from %v to %v", text, e.At(0), e.At(1))
		}
	}
	for _, text := range []string{"", "fast", "steps(0)", "cubic-bezier(2, 0, 0, 1)", "cubic-bezier(0, 0)"} {
		if _, ok := parseEase(text); ok {
			t.Errorf("%q is understood", text)
		}
	}
}

func TestMix(t *testing.T) {
	for _, c := range []struct{ prop, from, to, want string }{
		{"opacity", "1", "0", "0.75"},
		{"transform", "none", "translateX(100px)", "matrix(1, 0, 0, 1, 25, 0)"},
		{"transform", "translateZ(0)", "translate3d(-100%, 0, 0)", "matrix(1, 0, 0, 1, -50, 0)"},
		{"transform", "translate(10px, 50%)", "translate(50%, 20px)", "matrix(1, 0, 0, 1, 32.5, 53.75)"},
		{"transform", "rotate(0deg)", "rotate(360deg)", "matrix(0, 1, -1, 0, 0, 0)"},
		{"transform", "scale(1)", "scale(3) translateY(8px)", "matrix(1.5, 0, 0, 1.5, 0, 3)"},
		{"transform", "matrix(1, 0, 0, 1, 40, 0)", "none", "matrix(1, 0, 0, 1, 30, 0)"},
		{"transform", "rotate(90deg)", "scale(1) rotate(90deg) scale(1)", "matrix(0, 1, -1, 0, 0, 0)"},
		{"color", "rgb(0, 0, 0)", "rgb(200, 100, 40)", "rgb(50, 25, 10)"},
		{"background-color", "transparent", "rgb(200, 100, 40)", "rgba(200, 100, 40, 0.251)"},
		{"width", "100px", "200px", "125px"},
		{"margin-left", "0px", "40px", "10px"},
		{"border-top-left-radius", "0px", "8px", "2px"},
		{"visibility", "hidden", "visible", "visible"},
		{"font-weight", "400", "800", "500"},
	} {
		a, b := motionStyle(t, c.prop+":"+c.from), motionStyle(t, c.prop+":"+c.to)
		out := *b
		out.Mix(c.prop, a, b, 0.25)
		got := out.Computed(c.prop, nil)
		if c.prop == "transform" {
			m, _ := out.TransformMatrix(200, 130)
			got = m.String()
		}
		if got != c.want {
			t.Errorf("%s from %s to %s is %s, want %s", c.prop, c.from, c.to, got, c.want)
		}
		for i, k := range []float64{0, 1} { // the ends are what they were
			end := []*Style{a, b}[i]
			out.Mix(c.prop, a, b, k)
			m, _ := out.TransformMatrix(200, 130)
			want, _ := end.TransformMatrix(200, 130)
			if out.Computed(c.prop, nil) != end.Computed(c.prop, nil) && c.prop != "transform" || m.String() != want.String() {
				t.Errorf("%s from %s to %s is %s at %v", c.prop, c.from, c.to, out.Computed(c.prop, nil), k)
			}
		}
	}
}

func TestComputedMotion(t *testing.T) {
	for _, c := range [][3]string{
		{"transition: opacity .3s, width 200ms 1s", "transition-duration", "0.3s, 0.2s"},
		{"transition: opacity .3s, width 200ms 1s", "transition-property", "opacity, width"},
		{"transition: opacity .3s, width 200ms 1s", "transition-delay", "0s, 1s"},
		{"color: red", "transition-duration", "0s"}, {"color: red", "transition-property", "all"}, {"color: red", "animation-name", "none"},
		{"animation: a 2s", "animation-name", "a"}, {"animation: a 2s", "animation-duration", "2s"},
	} {
		if got := motionStyle(t, c[0]).Computed(c[1], nil); got != c[2] {
			t.Errorf("%s of %s is %s, want %s", c[1], c[0], got, c[2])
		}
	}
}
