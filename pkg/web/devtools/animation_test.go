package devtools

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const animationPage = `<!doctype html><title>Animations</title><style>
@keyframes slide { from { left: 0 } 30% { left: 50px; animation-timing-function: ease-in } to { left: 100px } }
@keyframes glow { 50% { opacity: .2 } }
div { position: relative; width: 50px; height: 20px }
#a { animation: slide 20s ease-out 1s 3 alternate both }
#b, #c { animation: glow 30s infinite }
#d { transition: height 90s .2s, width 40s linear; background: teal }
#d.on { width: 200px; height: 90px }
#p { animation: slide 9s paused }
#q.on::before { content: "x"; animation: glow 8s steps(3) }
#s { height: 100px; overflow: scroll } #s > p { height: 900px }
</style><div id=a>a</div><div id=b>b</div><div id=c>c</div><div id=d>d</div><div id=p>p</div><div id=q>q</div><div id=s><p id=in>s</p></div>`

// TestAnimation: what the client hears of animations, and does with them.
func TestAnimation(t *testing.T) {
	at := site(t, map[string]string{"/": animationPage}) + "/"
	steps := []string{
		`Animation.getPlaybackRate`,
		`Animation.enable`,
		`run document.getElementById("d").className = "on"`,
		`Animation.setPaused {"animations":["A1"],"paused":true}`,
		`Animation.setPaused {"animations":["A1"],"paused":true}`,
		`Animation.seekAnimations {"animations":["A1"],"currentTime":5000}`,
		`Animation.getCurrentTime {"id":"A1"}`,
		`run console.assert(Math.abs(parseFloat(getComputedStyle(a).left) - 42.19) < .05); if (Math.abs(parseFloat(getComputedStyle(a).left) - 42.19) > .05) throw Error(getComputedStyle(a).left)`,
		`Animation.seekAnimations {"animations":["A1"],"currentTimes":[90000]}`,
		`Animation.getCurrentTime {"id":"A1"}`,
		`Animation.seekAnimations {"animations":["A1"],"currentTimes":[1,2]}`,
		`Animation.seekAnimations {"animations":["A1"]}`,
		`Animation.seekAnimations {"animations":["A1"],"currentTime":1,"currentTimes":[1]}`,
		`Animation.setPaused {"animations":["A1"],"paused":false}`,
		`run 1`,
		`Animation.setTiming {"animationId":"A2","duration":7000,"delay":300}`,
		`run 2`,
		`Animation.getCurrentTime {"id":"none"}`,
		`Animation.setTiming {"animationId":"none","duration":7000,"delay":300}`,
		`run window.w = a.animate([{color: "red"}, {color: "blue", offset: .25, easing: "ease-in-out"}, {color: "green"}], {duration: 60000, id: "tint", iterations: 2.5, iterationStart: .5, endDelay: 70, direction: "reverse", fill: "forwards", easing: "steps(4)"}); 0`,
		`Animation.resolveAnimation {"animationId":"A1"}`,
		`Animation.resolveAnimation {"animationId":"A2"}`,
		`Animation.resolveAnimation {"animationId":"A6"}`,
		`Animation.resolveAnimation {"animationId":"none"}`,
		`run w.pause()`,
		`run w.play()`,
		`run w.playbackRate = 2`,
		`run w.effect.updateTiming({duration: 50000})`,
		`run w.effect.setKeyframes({opacity: [0, .5, 1]})`,
		`run w.finish()`,
		`run w.cancel()`,
		`run q.className = "on"`,
		`run document.getElementById("d").className = ""`,
		`run window.v = c.animate({width: ["1px", "9px"]}, 100); 0`,
		`run window.n = new Animation(new KeyframeEffect(c, null, 1000)); 0`,
		`run n.play()`,
		`run window.o = document.getElementById("in").animate({opacity: [0, 1]}, {timeline: new ScrollTimeline({source: s})}); 0`,
		`run window.z = document.getElementById("in").animate({opacity: [0, 1]}, {timeline: new ViewTimeline({subject: document.getElementById("in")})}); 0`,
		`Animation.setPlaybackRate {"playbackRate":0}`,
		`Animation.getPlaybackRate`,
		`run window.t = document.timeline.currentTime; setTimeout(() => { if (document.timeline.currentTime !== t) document.title = "moved" }, 50)`,
		`run if (document.title === "moved") throw Error("the time goes on")`,
		`Animation.setPlaybackRate {"playbackRate":1e9}`,
		`Animation.setPlaybackRate {"playbackRate":0.1}`,
		`Animation.getPlaybackRate`,
		`Animation.releaseAnimations {"animations":["A1","A2"]}`,
		`Animation.getCurrentTime {"id":"A1"}`,
		`run document.getElementById("a").style.animationDuration = "3s"`,
		`Animation.disable`,
		`Animation.getPlaybackRate`,
		`run b.animate({width: ["1px", "9px"]}, 100); 0`,
	}
	ask := func(c asker) string {
		var b strings.Builder
		ids, css, nodes := map[string]string{}, map[string]string{}, map[string]string{}
		short := func(of map[string]string, letter string, v any) string {
			k := fmt.Sprint(v)
			if of[k] == "" {
				of[k] = letter + strconv.Itoa(len(of)+1)
			}
			return of[k]
		}
		var plain func(v any, paused bool) any
		plain = func(v any, paused bool) any {
			switch v := v.(type) {
			case []any:
				for i := range v {
					v[i] = plain(v[i], paused)
				}
			case map[string]any:
				paused = paused || v["pausedState"] == true
				for _, k := range slices.Sorted(maps.Keys(v)) {
					one := v[k]
					switch k {
					case "id":
						v[k] = short(ids, "A", one)
					case "objectId":
						v[k] = "some"
					case "cssId":
						v[k] = short(css, "C", one)
					case "backendNodeId", "sourceNodeId", "subjectNodeId":
						v[k] = short(nodes, "N", one)
					case "startTime", "currentTime", "duration":
						f, ok := one.(float64)
						if ok && (f != 0 || k == "currentTime") && !paused && v["viewOrScrollTimeline"] == nil && (k != "duration" || math.Mod(f, 100) != 0) {
							v[k] = "some"
						} else if ok {
							v[k] = math.Round(f*1e6) / 1e6
						}
					default:
						v[k] = plain(one, paused)
					}
				}
			}
			return v
		}
		for _, step := range steps {
			fmt.Fprintf(&b, "=== %s\n", step)
			what, rest, _ := strings.Cut(step, " ")
			var got []string
			if what == "run" {
				got = c.run(rest)
			} else {
				for id, name := range ids {
					rest = strings.ReplaceAll(rest, `"`+name+`"`, strconv.Quote(id))
				}
				got = c.do(what, rest)
				if strings.Contains(rest, `"animations"`) || strings.Contains(rest, `"animationId"`) {
					got = append(got, c.run("0")...) // when the frame comes that says what became of it
				}
			}
			// Those that end and those that begin come in the order of the elements in
			// Gomium, and one after the other in Chromium.
			slices.SortStableFunc(got, func(a, b string) int {
				x, y := strings.Contains(a, "animationCanceled"), strings.Contains(b, "animationCanceled")
				switch {
				case x && y:
					return strings.Compare(a, b)
				case x:
					return -1
				case y:
					return 1
				}
				return 0
			})
			for _, m := range got {
				var v map[string]any
				if err := json.Unmarshal([]byte(m), &v); err != nil {
					t.Fatal(err)
				}
				delete(v, "id")
				j, _ := json.Marshal(plain(v, false))
				b.WriteString(strings.ReplaceAll(string(j), `,"`, ",\n \"") + "\n")
			}
		}
		return b.String()
	}
	file := filepath.Join("testdata", "animation.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, at))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	cut := func(s string) []string { return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n=== ") }
	g, w := cut(ask(newOwn(t, at))), cut(string(want))
	for i := range w {
		if g[i] != w[i] {
			t.Errorf("--- got\n%s\n--- want\n%s", g[i], w[i])
		}
	}
}

// TestAnimationNews: of an animation that a style changes, of a transition that ends before
// a frame has come, and of animations in a frame that comes later.
func TestAnimationNews(t *testing.T) {
	at := site(t, map[string]string{"/": animationPage, "/in": `<style>@keyframes in { to { left: 9px } } p { position: relative; animation: in 30s }</style><p>in`}) + "/"
	c := newTalker(t, newTab(t, at))
	c.must("Animation.enable", "{}")
	heard := func(event, part string, n int) {
		t.Helper()
		for wait := 0; ; wait++ {
			got := 0
			for _, e := range c.said() {
				if strings.Contains(e, `"Animation.`+event+`"`) && strings.Contains(e, part) {
					got++
				}
			}
			if got >= n {
				return
			}
			if wait > 200 {
				t.Fatalf("%s with %s: %d times, not %d, in %q", event, part, got, n, c.said())
			}
			c.b.tick()
			time.Sleep(5 * time.Millisecond)
		}
	}
	heard("animationStarted", `"name":"glow"`, 2)
	c.eval(`b.style.animationDuration = "12s"`)
	heard("animationUpdated", `"duration":12000`, 1)
	c.eval(`b.style.animationTimingFunction = "linear"`)
	heard("animationUpdated", `"easing":"linear"`, 1)
	c.eval(`a.style.transition = "opacity 1s"; a.offsetTop; a.style.opacity = ".5"; a.offsetTop; a.style.transition = "none"; a.offsetTop`)
	heard("animationCanceled", "", 1)
	c.eval(`document.body.append(Object.assign(document.createElement("iframe"), {src: "/in"}))`)
	heard("animationStarted", `"name":"in"`, 1)
	starts := map[string]float64{} // by the page's clock, also in a frame that came later
	heard("animationUpdated", `"name":"in"`, 1)
	for _, e := range c.said() {
		var m struct {
			Params struct {
				Animation struct {
					Name      string
					StartTime float64
				}
			}
		}
		if json.Unmarshal([]byte(e), &m) == nil && m.Params.Animation.StartTime > 0 {
			starts[m.Params.Animation.Name] = m.Params.Animation.StartTime
		}
	}
	if starts["in"] <= starts["glow"] {
		t.Errorf("in a frame that came later: %v", starts)
	}
}
