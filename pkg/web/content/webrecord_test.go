package content

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/puremedia/vp8"
	"github.com/darianmavgo/puremedia/webm"
	"github.com/darianmavgo/puremedia/yuv"
)

const recordTools = `
	const c = document.createElement("canvas"), x = c.getContext("2d"), wait = (ms) => new Promise((y) => setTimeout(y, ms));
	c.width = 64; c.height = 48;
	let n = 0;
	const drawing = setInterval(() => { x.fillStyle = n++ % 2 ? "#f00" : "#e00"; x.fillRect(0, 0, 64, 48); }, 20);
	const watch = (r, said, parts) => { for (const t of ["start", "stop", "pause", "resume", "error", "dataavailable"]) r["on" + t] = (e) => {
		said.push(t + (e.error ? " " + e.error.name : "") + " " + r.state); if (e.data) parts.push(e.data); }; return new Promise((y) => r.addEventListener("stop", y)); };
`

// A canvas and silence are recorded, and the file has them.
func TestMediaRecorder(t *testing.T) {
	got := codecPage(t, recordTools+`
		const said = [], parts = [], track = c.captureStream().getTracks()[0], ac = new AudioContext(), to = ac.createMediaStreamDestination(), sound = to.stream.getTracks()[0];
		const quiet = new ConstantSourceNode(ac, { offset: 0 }); quiet.connect(to); quiet.start(); // without a source no sound comes, and no start
		const r = new MediaRecorder(new MediaStream([track, sound])), done = watch(r, said, parts);
		r.start(); said.push(r.state); await wait(500); r.pause(); await wait(100); r.resume(); await wait(100); r.stop(); said.push(r.state); await done;
		clearInterval(drawing);
		out = said.join() + " " + r.mimeType + " " + new Uint8Array(await new Blob(parts).arrayBuffer()).toBase64();`, Options{})
	said, file, _ := strings.Cut(got, " video/webm;codecs=vp8,opus ")
	if want := "recording,start recording,pause paused,resume recording,inactive,dataavailable inactive,stop inactive"; said != want {
		t.Fatalf("%.300s\nwant\n%s", said, want)
	}
	b, err := base64.StdEncoding.DecodeString(file)
	if err != nil {
		t.Fatal(err)
	}
	f, err := webm.Open(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(f.Tracks) != 2 {
		t.Fatal(err, len(b))
	}
	checkRed(t, f.Tracks[0], b, new(vp8.Decoder).Decode)
	if n := len(f.Tracks[1].Samples); n < 10 || f.Duration < 300*time.Millisecond {
		t.Errorf("%d pictures, %d packets, %v", len(f.Tracks[0].Samples), n, f.Duration)
	}
}

func checkRed(t *testing.T, track *mp4.Track, b []byte, decode func([]byte) (*image.YCbCr, error)) {
	t.Helper()
	if len(track.Samples) == 0 {
		t.Fatal("no pictures")
	}
	for _, s := range track.Samples {
		m, err := decode(b[s.Offset:][:s.Size])
		if err != nil {
			t.Fatal(err)
		}
		if m.Rect.Size() != image.Pt(64, 48) {
			t.Fatal(m.Rect)
		}
		if r, g, b, _ := m.At(30, 20).RGBA(); r>>8 < 200 || g>>8 > 40 || b>>8 > 40 {
			t.Fatal("not red:", r>>8, g>>8, b>>8)
		}
	}
}

// VP9 is written where a page asks for it.
func TestMediaRecorderVP9(t *testing.T) {
	got := codecPage(t, recordTools+`
		const said = [], parts = [], r = new MediaRecorder(c.captureStream(), { mimeType: "video/webm; codecs=vp9.0" }), done = watch(r, said, parts);
		r.start(); await wait(300); r.stop(); await done;
		clearInterval(drawing);
		out = MediaRecorder.isTypeSupported('video/x-matroska;codecs="vp9,opus"') + " " + r.mimeType + " " + new Uint8Array(await new Blob(parts).arrayBuffer()).toBase64();`, Options{})
	file, ok := strings.CutPrefix(got, "true video/webm;codecs=vp9 ")
	if !ok {
		t.Fatalf("%.300s", got)
	}
	b, err := base64.StdEncoding.DecodeString(file)
	if err != nil {
		t.Fatal(err)
	}
	f, err := webm.Open(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(f.Tracks) != 1 {
		t.Fatal(err, len(b))
	}
	var im *yuv.Image
	d := newVP9Decoder(nil, func(m *yuv.Image) error { im = m; return nil })
	checkRed(t, f.Tracks[0], b, func(b []byte) (*image.YCbCr, error) {
		if err := d.DecodeAt(context.Background(), b, 0); err != nil {
			return nil, err
		}
		m := image.NewYCbCr(image.Rect(0, 0, im.Width, im.Height), image.YCbCrSubsampleRatio420)
		for y := range im.Height {
			copy(m.Y[y*m.YStride:], im.Y[y*im.Stride:][:im.Width])
		}
		for y := range im.Height / 2 {
			for x := range im.Width / 2 {
				m.Cb[y*m.CStride+x], m.Cr[y*m.CStride+x] = im.CbCr[y*im.ChromaStride()+2*x], im.CbCr[y*im.ChromaStride()+2*x+1]
			}
		}
		return m, nil
	})
}

// What a playing video shows and sounds like is recorded too.
func TestRecordVideo(t *testing.T) {
	file, err := os.ReadFile("testdata/vp8.webm")
	if err != nil {
		t.Fatal(err)
	}
	got := codecPage(t, `const v = document.createElement("video"), parts = [];
		v.muted = true; v.src = URL.createObjectURL(new Blob([b64("`+base64.StdEncoding.EncodeToString(file)+`")], { type: "video/webm" }));
		const s = v.captureStream(), before = s.getTracks().length;
		await v.play();
		const r = new MediaRecorder(s), kinds = s.getTracks().map((t) => t.kind).join("+");
		r.ondataavailable = (e) => parts.push(e.data);
		r.start(); await new Promise((y) => r.onstop = y);
		const u = URL.createObjectURL(new Blob(parts)), w = document.createElement("video");
		w.src = u; await new Promise((y) => { w.onloadedmetadata = w.onerror = y; });
		out = [before, kinds, v.ended, s.active, s.getTracks().length, w.videoWidth === v.videoWidth, w.videoHeight === v.videoHeight, w.duration > 0].join();`, Options{})
	if want := "0,video,true,false,0,true,true,true"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestMediaRecorderErrors(t *testing.T) {
	got := codecPage(t, recordTools+`
		clearInterval(drawing);
		const s = c.captureStream(), log = [], r = new MediaRecorder(s);
		for (const o of [{ mimeType: "video/webm;codecs=theora" }, { mimeType: "x" }, { audioBitrateMode: 1 }, { videoKeyFrameIntervalCount: 1, videoKeyFrameIntervalDuration: 1 }]) log.push(failure(() => new MediaRecorder(s, o)));
		log.push(failure(() => r.pause()), failure(() => new MediaRecorder(new MediaStream()).start()), failure(() => new MediaRecorder(s, { mimeType: "audio/webm" }).start()));
		log.push(failure(() => c.captureStream(-1)), failure(() => c.captureStream(NaN)), failure(() => new BlobEvent("x")), failure(() => new BlobEvent("x", { data: 1 })), failure(() => new CanvasCaptureMediaStreamTrack()));
		// Odd sizes, sizes that change, and stopping in every state.
		for (const [w, h] of [[0, 0], [1, 1], [17, 3], [4000, 1], [64, 48]]) {
			c.width = w; c.height = h; x.fillRect(0, 0, 9, 9);
			const said = [], r = new MediaRecorder(c.captureStream()), done = watch(r, said, []);
			r.start(0); r.requestData(); c.width = w + 1; x.fillRect(0, 0, 5, 5); await wait(30); r.pause(); r.stop(); r.stop(); r.start(); r.stop(); await done;
			log.push(said.filter((v) => !v.startsWith("data")).join());
		}
		// Begun again at once, each time is told in full before the next.
		{
			const s = c.captureStream(), said = [], q = new MediaRecorder(s);
			const done = new Promise((ok) => { for (const k of ["start", "dataavailable", "stop"]) q.addEventListener(k, () => { if (said.push(k) === 30) ok(); }); });
			for (let i = 0; i < 10; i++) { q.start(); q.stop(); }
			await done;
			if (said.join() !== Array(10).fill("start,dataavailable,stop").join()) throw new Error("runs: " + said);
		}
		// Its track taken away: before a picture was recorded, and after.
		for (const drawn of [false, true]) {
			const s = c.captureStream(), t = s.getTracks()[0], said = [], q = new MediaRecorder(s), done = watch(q, said, []);
			const begun = new Promise((ok) => q.addEventListener("start", ok));
			q.start();
			if (drawn) { x.fillRect(0, 0, 9, 9); await begun; }
			s.removeTrack(t); await done;
			log.push(said.join());
		}
		out = log.join("\n");`, Options{})
	want := `NotSupportedError: Failed to construct 'MediaRecorder': Failed to initialize native MediaRecorder the type provided (video/webm;codecs=theora) is not supported.
NotSupportedError: Failed to construct 'MediaRecorder': Failed to initialize native MediaRecorder the type provided (x) is not supported.
TypeError: Failed to construct 'MediaRecorder': Failed to read the 'audioBitrateMode' property from 'MediaRecorderOptions': The provided value '1' is not a valid enum value of type BitrateMode.
NotSupportedError: Failed to construct 'MediaRecorder': Both videoKeyFrameIntervalDuration and videoKeyFrameIntervalCount can't be specified.
InvalidStateError: Failed to execute 'pause' on 'MediaRecorder': The MediaRecorder's state is 'inactive'.
NotSupportedError: Failed to execute 'start' on 'MediaRecorder': The MediaRecorder cannot start becausethere are no audio or video tracks available.
NotSupportedError: Failed to execute 'start' on 'MediaRecorder': There was an error starting the MediaRecorder.
NotSupportedError: Failed to execute 'captureStream' on 'HTMLCanvasElement': Given frame rate is not supported.
TypeError: Failed to execute 'captureStream' on 'HTMLCanvasElement': The provided double value is non-finite.
TypeError: Failed to construct 'BlobEvent': 2 arguments required, but only 1 present.
TypeError: Failed to construct 'BlobEvent': Failed to read the 'data' property from 'BlobEventInit': Failed to convert value to 'Blob'.
TypeError: Failed to construct 'CanvasCaptureMediaStreamTrack': Illegal constructor
`
	if !strings.HasPrefix(got, want) {
		t.Fatalf("%s\nwant\n%s", got, want)
	}
	lines := strings.Split(got[len(want):], "\n")
	if len(lines) != 7 {
		t.Fatalf("%q", lines)
	}
	for _, l := range lines[:5] {
		if !strings.HasPrefix(l, "start ") || !strings.Contains(l, "stop ") {
			t.Error(l)
		}
	}
	// Chromium 162 says that it started when the first picture is written, or else at the end.
	for i, state := range []string{"inactive", "recording"} {
		if l := lines[5+i]; l != "start "+state+",error InvalidModificationError inactive,dataavailable inactive,stop inactive" {
			t.Error(l)
		}
	}
}

// Sound at any rate comes out with its length and its pitch.
func TestRecordSound(t *testing.T) {
	for _, rate := range []int{8000, 44100, 48000, 96000} {
		var end []byte
		r := &recording{sound: true, soundBits: 128000, slice: -1, say: func(v ...any) {
			if len(v) > 1 {
				end = v[1].([]byte)
			}
		}}
		began, n := time.Now(), 0
		for i := range 100 {
			s := make([]float32, rate/100)
			for k := range s {
				s[k] = float32(0.5 * math.Sin(2*math.Pi*440*float64(n)/float64(rate)))
				n++
			}
			r.do(codecJob{what: "piece", piece: piece{samples: s, channels: 1, rate: rate, at: began.Add(time.Duration(i+1) * 10 * time.Millisecond)}})
		}
		r.do(codecJob{what: "end"})
		f, err := webm.Open(bytes.NewReader(end), int64(len(end)))
		if err != nil {
			t.Fatal(err)
		}
		d, _, _, err := openSound(f.Tracks[0])
		if err != nil {
			t.Fatal(err)
		}
		var turns, frames int
		var last float32
		for _, s := range f.Tracks[0].Samples {
			out, err := d.Decode(end[s.Offset:][:s.Size])
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range out[0] {
				if last < 0 && v >= 0 {
					turns++
				}
				last = v
			}
			frames += len(out[0])
		}
		if frames < 47000 || frames > 50000 || turns < 430 || turns > 450 {
			t.Errorf("%d Hz: %d frames, %d turns", rate, frames, turns)
		}
	}
}

// MP4 files have VP9 and Opus, in one go or in parts.
func TestMediaRecorderMP4(t *testing.T) {
	for _, slice := range []string{"", "50"} {
		got := codecPage(t, recordTools+`
			const said = [], parts = [], track = c.captureStream().getTracks()[0], ac = new AudioContext(), to = ac.createMediaStreamDestination(), sound = to.stream.getTracks()[0];
			const quiet = new ConstantSourceNode(ac, { offset: 0 }); quiet.connect(to); quiet.start();
			const r = new MediaRecorder(new MediaStream([track, sound]), { mimeType: "video/mp4" }), done = watch(r, said, parts);
			r.start(`+slice+`); await wait(400); r.stop(); await done;
			clearInterval(drawing);
			const can = ["video/mp4;codecs=vp9,opus", "audio/mp4", "video/mp4;codecs=VP9", "video/mp4;codecs=vp8", "audio/mp4;codecs=vp9", "video/mp4;codecs=pcm", "video/mp4;codecs=vp09.00.10.08"].map((t) => +MediaRecorder.isTypeSupported(t)).join("");
			out = can + " " + r.mimeType + " " + new Uint8Array(await new Blob(parts).arrayBuffer()).toBase64();`, Options{})
		file, ok := strings.CutPrefix(got, "1100000 video/mp4;codecs=vp9,opus ")
		if !ok {
			t.Fatalf("%.300s", got)
		}
		b, err := base64.StdEncoding.DecodeString(file)
		if err != nil {
			t.Fatal(err)
		}
		f, err := mp4.Open(bytes.NewReader(b), int64(len(b)))
		if err != nil || len(f.Tracks) != 2 {
			t.Fatal(err, len(b))
		}
		if a, b := len(f.Tracks[0].Samples), len(f.Tracks[1].Samples); a < 4 || b < 10 {
			t.Errorf("%d and %d samples", a, b)
		}
	}
}

// AV1 is written into WebM and MP4 where a page asks for it.
func TestMediaRecorderAV1(t *testing.T) {
	for _, c := range [][2]string{{"video/webm;codecs=AV1", "video/webm"}, {"video/mp4;codecs=av01.0.04M.08", "video/mp4"}} {
		got := codecPage(t, recordTools+`
			const said = [], parts = [], r = new MediaRecorder(c.captureStream(), { mimeType: "`+c[0]+`" }), done = watch(r, said, parts);
			r.start(); await wait(300); r.stop(); await done;
			clearInterval(drawing);
			const can = ["video/x-matroska;codecs=av01.1.04M.08,opus", "video/mp4;codecs=av01", "video/mp4;codecs=av1", "video/mp4;codecs=av01.1.04M.08", "audio/webm;codecs=av1", "audio/mp4;codecs=av01"].map((t) => +MediaRecorder.isTypeSupported(t)).join("");
			out = can + " " + r.mimeType + " " + new Uint8Array(await new Blob(parts).arrayBuffer()).toBase64();`, Options{})
		file, ok := strings.CutPrefix(got, "110000 "+c[1]+";codecs=av01 ")
		if !ok {
			t.Fatalf("%.300s", got)
		}
		b, err := base64.StdEncoding.DecodeString(file)
		if err != nil {
			t.Fatal(err)
		}
		var samples []mediaSample
		if c[1] == "video/mp4" {
			f, err := mp4.Open(bytes.NewReader(b), int64(len(b)))
			if err != nil || len(f.Tracks) != 1 || f.Tracks[0].Codec != "av01" {
				t.Fatal(err, len(b))
			}
			samples = samplesOf(f.Tracks[0], b, forever, 0)
		} else {
			st, err := openWebM(bytes.NewReader(b), int64(len(b)))
			if err != nil {
				t.Fatal(err)
			}
			st.play(st.tracks())
			if samples, err = readAll(st); err != nil {
				t.Fatal(err)
			}
		}
		pictures := 0
		d := newAV1Decoder(func(*yuv.Image) error { pictures++; return nil })
		for _, s := range samples {
			if err := d.DecodeAt(t.Context(), s.data, s.show); err != nil {
				t.Fatal(err)
			}
		}
		if pictures < 3 || pictures != len(samples) {
			t.Errorf("%s: %d pictures of %d samples", c[0], pictures, len(samples))
		}
	}
}
