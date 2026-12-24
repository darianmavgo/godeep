package content

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// serveFiles is a server on this machine that has each body at its path.
func serveFiles(t *testing.T, files map[string]string) (*httptest.Server, *fetch.Fetcher) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, r.URL.Path, time.Time{}, strings.NewReader(files[r.URL.Path]))
	}))
	t.Cleanup(srv.Close)
	return srv, fetch.New()
}

func pngOf(t *testing.T, w, h int) string {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// What Chromium 156 does in a window of 1024 by 768.
func TestPictureZooms(t *testing.T) {
	srv, f := serveFiles(t, map[string]string{"/big.png": pngOf(t, 3000, 2000), "/tall.png": pngOf(t, 300, 3000), "/small.png": pngOf(t, 100, 80)})
	for _, c := range []struct {
		name         string
		w, h         string
		x, y         float64
		fullW, fullH string
		left, top    float64
	}{
		{"big", "1024", "682", 253.7, 169.1, "3000", "2000", 231, 0},
		{"tall", "76", "768", 512, 384, "300", "3000", 0, 1116},
		{"small", "", "", 512, 384, "", "", 0, 0},
	} {
		p, err := LoadWithOptions(t.Context(), srv.URL+"/"+c.name+".png", Options{Fetcher: f, ViewportWidth: 1024, ViewportHeight: 768})
		if err != nil {
			t.Fatal(err)
		}
		if p.Runtime != nil {
			t.Error(c.name, "started the engine")
		}
		p.LayoutBox(1024, nil)
		img := p.Doc.First("img")
		is := func(when, w, h, cursor string) {
			t.Helper()
			_, cur := p.HoverInfo(512, 384)
			if img.Get("width") != w || img.Get("height") != h || cur != cursor {
				t.Errorf("%s %s: %q×%q, %s; want %q×%q, %s", c.name, when, img.Get("width"), img.Get("height"), cur, w, h, cursor)
			}
		}
		in, out := "zoom-in", "zoom-out"
		if c.w == "" {
			in, out = "default", "default"
			if x, y, _, _, _ := p.Rect(img); x != 462 || y != 344 {
				t.Errorf("small: at %v, %v", x, y)
			}
		}
		is("at first", c.w, c.h, in)
		p.Click(c.x, c.y, nil)
		is("clicked", c.fullW, c.fullH, out)
		if x, y := p.ScrollOffset(p.own.box); x < c.left-2 || x > c.left+2 || y < c.top-2 || y > c.top+2 {
			t.Errorf("%s: scrolled to %v, %v; want %v, %v", c.name, x, y, c.left, c.top)
		}
		p.Click(512, 384, nil)
		is("clicked again", c.w, c.h, in)
		if c.name == "big" {
			p.SetViewport(600, 700)
			p.LayoutBox(600, nil)
			is("in a small window", "600", "400", in)
			p.SetViewport(3100, 2100)
			p.LayoutBox(3100, nil)
			is("in a large window", "3000", "2000", "default")
		}
		p.Close()
	}
}

// Its texts are what Chromium 156 shows for these.
func TestPrettyJSON(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"b":1.50,"a":[1,2,{"x":"é\u00e9 <b>"}],"e":[],"o":{},"n":null,"big":12345678901234567890}`,
			"{\n  \"b\": 1.5,\n  \"a\": [1, 2, {\n      \"x\": \"éé \\u003Cb\\u003E\"\n    }\n  ],\n  \"e\": [],\n  \"o\": {\n\n  },\n  \"n\": null,\n  \"big\": 1.2345678901234567e+19\n}\n"},
		{`{"a":["x","y"],"b":["x",1,2],"c":[1,"x",2,3],"d":[[1],[2,[3]],4],"e":[1,2,3],"f":[{},{"a":1}],"g":[[],[]],"h":[true,null,"s"]}`,
			"{\n  \"a\": [\n    \"x\",\n    \"y\"\n  ],\n  \"b\": [\n    \"x\",\n    1, 2],\n  \"c\": [1, \"x\",\n    2, 3],\n  \"d\": [\n    [1],\n    [2, [3]\n    ],\n    4],\n  \"e\": [1, 2, 3],\n  \"f\": [\n    {\n\n    },\n    {\n      \"a\": 1\n    }\n  ],\n  \"g\": [\n    [],\n    []\n  ],\n  \"h\": [true, null, \"s\"\n  ]\n}\n"},
		{`[1,-0,0.1,1e21,1E5,1e-7,100000000000,123456789012,2147483648,-5,1.0,3.14159265358979,1e300,0.000001,123456.789,4.35,1e20,-1.5e-9]`,
			"[1, 0, 0.1, 1e+21, 100000, 1e-7, 100000000000, 123456789012, 2147483648, -5, 1, 3.14159265358979, 1e+300, 0.000001, 123456.789, 4.35, 1e+20, -1.5e-9]\n"},
		{`[1e13,1e17,1e18,123456789012345678,1234567890123456789,1e-5,1.5e-6,123e-9,9007199254740993,-1e18]`,
			"[10000000000000, 100000000000000000, 1e+18, 123456789012345680, 1.2345678901234568e+18, 0.00001, 0.0000015, 1.23e-7, 9007199254740992, -1e+18]\n"},
		{`{"s":"a\/b\\c\"d\n\t\r\b\f\u0001\u007f\u2028&'<>😀é\ud83d\ude00\u000b","":3,"k<\n":4}`,
			"{\n  \"s\": \"a/b\\\\c\\\"d\\n\\t\\r\\b\\f\\u0001\x7f\u2028&'\\u003C\\u003E😀é😀\\u000B\",\n  \"\": 3,\n  \"k\\u003C\\n\": 4\n}\n"},
		{`{"a":1,"b":3,"a":2}`, "{\n  \"a\": 2,\n  \"b\": 3\n}\n"},
		{`"top"`, "\"top\"\n"},
		{" [1,\n 2] ", "[1, 2]\n"},
		{`{"b":1,`, ""}, {`{"b":1,/*c*/"a":2}`, ""}, {`{"a":1} x`, ""}, {`{"a":"\ud83d"}`, ""}, {"[\"a\tb\"]", ""}, {`["\x41\v"]`, ""}, {`[1e400]`, ""},
		{`[01]`, ""}, {`[1,]`, ""}, {``, ""}, {`{`, ""}, {`"`, ""}, {`"\`, ""}, {`"\u12`, ""}, {`-`, ""}, {`{"a"`, ""},
		{strings.Repeat("[", 1001) + strings.Repeat("]", 1001), ""},
	} {
		if got, ok := prettyJSON(c.in); got != c.want || ok != (c.want != "") {
			t.Errorf("%.60s: %v\n%q\n%q", c.in, ok, got, c.want)
		}
	}
	if got, _ := prettyJSON(strings.Repeat("[", 1000) + strings.Repeat("]", 1000)); len(got) != 2000001 {
		t.Errorf("a thousand deep: %d", len(got))
	}
}

func FuzzPrettyJSON(f *testing.F) {
	f.Add(`{"a":[1,-2.5e3,"\u00e9\n",{"b":null}],"c":true}`)
	f.Add(`["\ud83d\ude00<",[],{}]`)
	f.Fuzz(func(t *testing.T, s string) {
		once, ok := prettyJSON(s)
		if !ok {
			return
		}
		if again, ok := prettyJSON(once); !ok || again != once {
			t.Fatalf("%q\n%q\n%q", s, once, again)
		}
	})
}

func TestPrettyPrintBox(t *testing.T) {
	const raw = "{\"a\":1,\n\"b\":[2]}"
	srv, f := serveFiles(t, map[string]string{"/a.json": raw, "/bad.json": `{"a":`})
	p, err := LoadWithOptions(t.Context(), srv.URL+"/a.json", Options{Fetcher: f, ViewportWidth: 1024, ViewportHeight: 768})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(1024, nil)
	pre := p.Doc.First("pre")
	box := p.own.box
	if box == nil {
		t.Fatal("there is no box")
	}
	x, y, w, h, _ := p.Rect(box)
	// It is at 87 in Chromium, after words that are as wide as the font has them.
	if x < 80 || x > 110 || y < 2 || y > 5 || w != 13 || h != 13 {
		t.Errorf("the box is at %v,%v %v×%v", x, y, w, h)
	}
	if _, y, _, _, _ := p.Rect(pre); y != 13 {
		t.Errorf("the text is at %v", y)
	}
	for i, at := range []float64{x + 5, 30, x + 5} { // the box, and its words
		p.Click(at, y+5, nil)
		p.LayoutBox(1024, nil)
		want := raw
		if i%2 == 0 {
			want = "{\n  \"a\": 1,\n  \"b\": [2]\n}\n"
		}
		if got := pre.TextContent(); got != want {
			t.Errorf("click %d: %q", i, got)
		}
	}
	if p.Runtime != nil {
		t.Error("started the engine")
	}
}

func TestMediaDocument(t *testing.T) {
	srv, f := serveFiles(t, map[string]string{"/a.wav": string(beepWAV), "/a.mp3": string(beepMP3), "/a.mp4": string(beepAudio)})
	for _, name := range []string{"/a.wav", "/a.mp3", "/a.mp4"} {
		p, err := LoadWithOptions(t.Context(), srv.URL+name, Options{Fetcher: f, ViewportWidth: 1024, ViewportHeight: 768, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		if p.Runtime == nil {
			t.Fatal(name, "has no player")
		}
		p.LayoutBox(1024, nil)
		if x, y, w, h, _ := p.Rect(p.own.picture); x != 362 || y != 309 || w != 300 || h != 150 {
			t.Errorf("%s is at %v,%v %v×%v", name, x, y, w, h)
		}
		until := func(what, js string) {
			t.Helper()
			for end := time.Now().Add(8 * time.Second); ; time.Sleep(2 * time.Millisecond) {
				p.Tick()
				v, err := p.Runtime.EvalValue(`(v => !!(`+js+`))(document.querySelector("video"))`, "test")
				if err != nil {
					t.Fatal(err)
				}
				if v == "true" {
					return
				}
				if time.Now().After(end) {
					t.Fatalf("%s: %s: %+v, %v", name, what, p.own.picture.Media, p.Console)
				}
			}
		}
		until("plays by itself", "!v.paused && v.currentTime > 0")
		space := KeyInputEvent{Key: " ", Text: " "}
		p.KeyDown(nil, space)
		p.KeyUp(nil, space)
		until("the space bar pauses", "v.paused || v.ended")
		p.KeyDown(nil, space)
		p.KeyUp(nil, space)
		until("and plays on", "!v.paused")
		p.Close()
	}
}
