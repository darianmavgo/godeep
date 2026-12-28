package devtools

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
)

const coloured = `<style>body { margin: 0; background: rgb(200, 0, 0); height: 3000px }</style>
<script>const paint = (c) => { document.body.style.background = c; }</script>`

func (c *protocol) events(method string, l *[]map[string]any, events string) {
	for _, line := range strings.Split(events, "\n") {
		if name, params, _ := strings.Cut(line, " "); name == method {
			m := map[string]any{}
			if err := json.Unmarshal([]byte(params), &m); err != nil {
				c.t.Fatal(err)
			}
			*l = append(*l, m)
		}
	}
}

// TestScreencast shows a page to a client that is slow to say that it has a picture.
func TestScreencast(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": coloured})+"/")
	c := connect(t, b)
	c.want("Page.startScreencast", `{"maxFramesInFlight":0}`, "maxFramesInFlight must be a positive integer")
	c.want("Page.startScreencast", `{"format":"gif"}`, "Invalid image format")
	c.want("Page.startScreencast", `{"format":"jpeg","maxWidth":200,"maxFramesInFlight":1,"sendLastFrame":true}`, "{}")
	c.want("Page.startScreencast", `{}`, "Screencast is already active")
	c.want("Page.startScreenRecording", `{}`, "Screencast is already active")
	var l []map[string]any
	until := func(n int) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); len(l) < n; {
			if time.Now().After(end) {
				t.Fatalf("%d pictures, want %d", len(l), n)
			}
			_, e := c.ask("Runtime.evaluate", `{"expression":"1"}`)
			c.events("Page.screencastFrame", &l, e)
		}
	}
	colour := func(e map[string]any) (at image.Rectangle, r, g int) {
		data, err := base64.StdEncoding.DecodeString(e["data"].(string))
		if err != nil {
			t.Fatal(err)
		}
		m, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		x, y, _, _ := m.At(10, 10).RGBA()
		return m.Bounds(), int(x >> 8), int(y >> 8)
	}
	until(1)
	if at, r, g := colour(l[0]); at.Dx() != 200 || at.Dy() != 150 || r < 190 || g > 10 {
		t.Errorf("the first picture: %v, red %d, green %d", at, r, g)
	}
	c.ask("Runtime.evaluate", `{"expression":"paint('rgb(0, 200, 0)'); scrollTo(0, 100)"}`)
	for end := time.Now().Add(400 * time.Millisecond); time.Now().Before(end); {
		_, e := c.ask("Runtime.evaluate", `{"expression":"1"}`)
		c.events("Page.screencastFrame", &l, e)
	}
	if len(l) != 1 {
		t.Errorf("%d pictures before the first was taken", len(l))
	}
	id, _ := json.Marshal(map[string]any{"sessionId": l[0]["sessionId"]})
	_, e := c.ask("Page.screencastFrameAck", string(id))
	c.events("Page.screencastFrame", &l, e)
	until(2)
	if _, r, g := colour(l[1]); r > 10 || g < 190 {
		t.Errorf("the second picture: red %d, green %d", r, g)
	}
	if m := l[1]["metadata"].(map[string]any); m["deviceWidth"] != 800.0 || m["scrollOffsetY"] != 100.0 {
		t.Errorf("of the second picture: %v", m)
	}
	c.want("Page.stopScreencast", `{}`, "{}")
}

// TestScreenRecording films a page that becomes green.
func TestScreenRecording(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": coloured})+"/")
	c := connect(t, b)
	c.want("Page.stopScreenRecording", `{}`, "No active screen recording")
	c.want("Page.startScreenRecording", `{"captureArea":"moon"}`, "Unknown captureArea")
	c.want("Page.startScreenRecording", `{"maxWidth":1}`, "maxWidth and maxHeight must be between 2 and 32767, and their product at most 536870911")
	began, _ := c.ask("Page.startScreenRecording", `{"maxWidth":160,"maxHeight":160}`)
	wait := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			c.ask("Runtime.evaluate", `{"expression":"1"}`)
		}
	}
	wait(700 * time.Millisecond)
	c.ask("Runtime.evaluate", `{"expression":"paint('rgb(0, 200, 0)')"}`)
	wait(700 * time.Millisecond)
	c.want("Page.stopScreenRecording", `{}`, began)
	var in struct{ Stream string }
	if err := json.Unmarshal([]byte(began), &in); err != nil {
		t.Fatal(err)
	}
	var file []byte
	for {
		got, _ := c.ask("IO.read", `{"handle":"`+in.Stream+`"}`)
		var part struct {
			Data []byte
			EOF  bool
		}
		if err := json.Unmarshal([]byte(got), &part); err != nil {
			t.Fatal(got, err)
		}
		if file = append(file, part.Data...); part.EOF {
			break
		}
	}
	f, err := mp4.Open(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Tracks) != 1 { // what is seen in it: content's TestScreenFile
		t.Fatalf("%d tracks", len(f.Tracks))
	}
	if v := f.Tracks[0]; v.Codec != "av01" || v.Width != 160 || v.Height != 120 || len(v.Samples) < 3 || v.Samples[len(v.Samples)-1].Show < time.Second {
		t.Errorf("%s, %d by %d, %d pictures", v.Codec, v.Width, v.Height, len(v.Samples))
	}
}
