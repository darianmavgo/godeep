package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// told are the players that the Media panel heard of, as lines.
type mediaTold struct {
	order []string
	lines map[string][]string
	props map[string]map[string]string
	nodes map[string]int
}

func heardOf(t *testing.T, events []string) *mediaTold {
	t.Helper()
	m := &mediaTold{lines: map[string][]string{}, props: map[string]map[string]string{}, nodes: map[string]int{}}
	for _, e := range events {
		var x struct {
			Method string
			Params struct {
				Player struct {
					PlayerID  string
					DOMNodeID int
				}
				PlayerID   string
				Properties []struct{ Name, Value string }
				Events     []struct {
					Timestamp float64
					Value     string
				}
				Messages []struct{ Level, Message string }
				Errors   []struct {
					ErrorType string
					Code      int
					Stack     []struct{ File string }
				}
			}
		}
		if err := json.Unmarshal([]byte(e), &x); err != nil {
			t.Fatal(err)
		}
		id := x.Params.PlayerID
		if x.Method == "Media.playerCreated" {
			id = x.Params.Player.PlayerID
			m.order, m.props[id], m.nodes[id] = append(m.order, id), map[string]string{}, x.Params.Player.DOMNodeID
		} else if strings.HasPrefix(x.Method, "Media.") && m.props[id] == nil {
			t.Fatalf("nothing said that %s was made: %s", id, e)
		}
		for _, p := range x.Params.Properties {
			m.props[id][p.Name] = p.Value
		}
		for _, p := range x.Params.Events {
			var v map[string]any
			if err := json.Unmarshal([]byte(p.Value), &v); err != nil || p.Timestamp <= 0 {
				t.Fatalf("event %q at %v: %v", p.Value, p.Timestamp, err)
			}
			line := fmt.Sprint(v["event"])
			for _, k := range []string{"pipeline_state", "duration", "dimensions", "seek_target"} {
				if v[k] != nil {
					line += " " + fmt.Sprint(v[k])
				}
			}
			m.lines[id] = append(m.lines[id], line)
		}
		for _, p := range x.Params.Errors {
			line := fmt.Sprintf("%s %d", p.ErrorType, p.Code)
			if len(p.Stack) != 1 || !strings.HasPrefix(p.Stack[0].File, "pkg/web/") {
				t.Errorf("an error's place: %v", p.Stack)
			}
			m.lines[id] = append(m.lines[id], line)
		}
	}
	return m
}

func TestMediaPanel(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("../content/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	b := newTab(t, site(t, map[string]string{"/": `<!DOCTYPE html><title>Media page</title><video id=v src=pictures.webm muted preload=metadata></video><script>
const once = (el, n) => new Promise((r) => el.addEventListener(n, r, {once: true})), v = document.getElementById("v");
async function run() {
  await v.play(); v.pause(); v.currentTime = 0.2; await once(v, "seeked"); await v.play(); await once(v, "ended");
  for (const src of ["text.webm", "none.webm", "data:video/mp4;base64,AAAA"]) { const b = document.createElement("video"); b.src = src; await once(b, "error"); (globalThis.kept ||= []).push(b); }
  v.removeAttribute("src"); v.load(); globalThis.done = true;
}
</script>`, "/pictures.webm": read("pictures-av1.webm"), "/text.webm": "no media at all"})+"/")
	c := newTalker(t, b)
	c.must("Media.enable", "{}")
	c.eval("run().catch((e) => { globalThis.done = String(e) }), 1")
	for start := time.Now(); c.eval("String(globalThis.done)") == "undefined" && time.Since(start) < 40*time.Second; {
		b.tick()
	}
	c.evals("String(globalThis.done)", "true")
	b.tick()
	m := heardOf(t, c.said())
	if len(m.order) != 4 {
		t.Fatalf("%d players", len(m.order))
	}
	v := m.order[0]
	for name, want := range map[string]string{"kFrameTitle": "Media page", "kVideoDecoderName": "GoAV1Decoder", "kIsPlatformVideoDecoder": "false", "kRendererName": "RendererImpl", "kStartTime": "0.0"} {
		if got := m.props[v][name]; got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"kFrameUrl", "kTotalBytes", "kMaxDuration", "kResolution", "kBitrate", "kIsStreaming"} {
		if m.props[v][name] == "" {
			t.Errorf("no %s", name)
		}
	}
	var tracks []map[string]any
	if err := json.Unmarshal([]byte(m.props[v]["kVideoTracks"]), &tracks); err != nil || len(tracks) != 1 || tracks[0]["codec"] != "av1" || tracks[0]["profile"] != "av1 profile main" {
		t.Errorf("tracks %v, %v", tracks, err)
	}
	if m.nodes[v] == 0 {
		t.Error("the element isn't said")
	}
	at := 0
	for _, want := range []string{"kMediaLogCreated", "kWebMediaPlayerCreated", "kLoad", "kPipelineStateChange kStarting", "kDurationChanged", "kPipelineStateChange kPlaying", "kPause", "kSeek 0.2",
		"kPipelineStateChange kSeeking", "kPipelineStateChange kPlaying", "kEnded", "kPause", "kPipelineStateChange kStopping", "kPipelineStateChange kStopped", "kWebMediaPlayerDestroyed"} {
		i := slices.IndexFunc(m.lines[v][at:], func(l string) bool { return strings.HasPrefix(l, want) })
		if i < 0 {
			t.Fatalf("no %s after the first %d of %q", want, at, m.lines[v])
		}
		at += i + 1
	}
	const failed = "PipelineStatus::DEMUXER_ERROR_COULD_NOT_OPEN 12"
	for i, want := range []bool{true, false, true} {
		if got := slices.Contains(m.lines[m.order[i+1]], failed); got != want {
			t.Errorf("broken file %d: %q", i, m.lines[m.order[i+1]])
		}
	}
	// Who comes later hears all of it.
	late := newTalker(t, b)
	late.must("Media.enable", "{}")
	l := heardOf(t, late.said())
	for i, id := range m.order {
		if len(l.order) != len(m.order) || l.order[i] != id || !slices.Equal(l.lines[id], m.lines[id]) || len(l.props[id]) != len(m.props[id]) {
			t.Errorf("player %d: later %q, first %q", i, l.lines[id], m.lines[id])
		}
	}
	// And after disable nothing more.
	c.must("Media.disable", "{}")
	n := len(c.said())
	c.eval("new Audio('none.mp3').play().catch(() => {}), 1")
	b.tick()
	for _, e := range c.said()[n:] {
		if strings.Contains(e, "Media.player") {
			t.Error("after disable: " + e)
		}
	}
}
