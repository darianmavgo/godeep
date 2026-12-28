package content

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
	"github.com/darianmavgo/puremedia/webm"
	"github.com/darianmavgo/puremedia/yuv"
)

// codecVideos are videos by WebCodecs' names.
func codecVideos(t testing.TB) map[string][]mediaSample {
	t.Helper()
	all := map[string][]mediaSample{}
	ivf := testFile(t, "../../vp9/clips/odd.ivf")
	for b := ivf[32:]; len(b) > 12 && len(all["vp09.00.10.08"]) < 12; {
		n := binary.LittleEndian.Uint32(b)
		all["vp09.00.10.08"] = append(all["vp09.00.10.08"], mediaSample{data: b[12:][:n]})
		b = b[12+n:]
	}
	for name, b := range map[string][]byte{"vp8": testFile(t, "testdata/vp8.webm"), "av01.0.04M.08": testFile(t, "testdata/pictures-av1.webm")} {
		f, err := webm.Open(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(name, err)
		}
		for _, track := range f.Tracks {
			if track.Kind == "vide" {
				s := samplesOf(track, b, f.Duration, 0)
				all[name] = s[:min(len(s), 12)]
			}
		}
		if len(all[name]) == 0 {
			t.Fatal(name, "no video")
		}
	}
	return all
}

func openTestVideo(name string, show func(*yuv.Image) error) VideoDecoder {
	switch name {
	case "vp8":
		return &vp8Decoder{show: show}
	case "vp09.00.10.08":
		return newVP9Decoder(nil, show)
	}
	return newAV1Decoder(show)
}

func inMode(t testing.TB, name string) *fetch.Fetcher {
	t.Helper()
	m, err := mode.Builtin().Mode(name, mode.Platform())
	if err != nil {
		t.Fatal(err)
	}
	f := fetch.New()
	f.SetMode(m)
	return f
}

// VideoDecoder gives what the decoders do, with the chunks' times.
func TestVideoDecoder(t *testing.T) {
	for name, samples := range codecVideos(t) {
		sum, pictures := sha256.New(), 0
		d := openTestVideo(name, func(im *yuv.Image) error {
			_, b, err := planar(im, im.Width, im.Height)
			sum.Write(b)
			pictures++
			return err
		})
		var chunks []string
		for i, s := range samples {
			if err := d.DecodeAt(t.Context(), s.data, time.Duration(i)*time.Millisecond); err != nil {
				t.Fatal(name, err)
			}
			chunks = append(chunks, base64.StdEncoding.EncodeToString(s.data))
		}
		if err := d.Flush(t.Context()); err != nil {
			t.Fatal(name, err)
		}
		d.Close()
		list, _ := json.Marshal(chunks)
		got := codecPage(t, fmt.Sprintf(`
			const config = { codec: %q }, frames = [];
			const can = (await VideoDecoder.isConfigSupported(config)).supported;
			const d = new VideoDecoder({ error: (e) => { out = "error " + e; }, output: (f) => frames.push(f) });
			d.configure(config);
			%s.forEach((c, i) => d.decode(new EncodedVideoChunk({ type: i ? "delta" : "key", timestamp: i * 1000, duration: 7 + i, data: b64(c) })));
			await d.flush();
			const all = [];
			for (const f of frames) { const b = new Uint8Array(f.allocationSize()); await f.copyTo(b); all.push(b); }
			const sum = new Uint8Array(await crypto.subtle.digest("SHA-256", await new Blob(all).arrayBuffer())).toHex();
			const f = frames.at(-1);
			const say = [can, frames.length, f.format, f.timestamp, f.duration, sum, d.decodeQueueSize];
			frames.forEach((f) => f.close());
			out = [...say, f.format, f.codedWidth].join();`, name, list), Options{Fetcher: inMode(t, "chromium162")})
		n := len(samples) - 1
		if want := fmt.Sprintf("true,%d,I420,%d,%d,%x,0,,0", pictures, n*1000, 7+n, sum.Sum(nil)); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

// What a mode doesn't play, its VideoDecoder doesn't take.
func TestVideoDecoderModes(t *testing.T) {
	const ask = `
		const all = [];
		for (const codec of ["vp8", "vp09.00.10.08", "vp09.02.10.10", "av01.0.04M.08", "avc1.42001e", "hev1.1.6.L93.B0", "vp9", "opus", " "])
			all.push(codec + " " + await VideoDecoder.isConfigSupported({ codec, codedWidth: 64, codedHeight: 64 }).then((r) => r.supported, (e) => e.name));
		out = all.join();`
	const want = "vp8 true,vp09.00.10.08 true,vp09.02.10.10 true,av01.0.04M.08 true,avc1.42001e false,hev1.1.6.L93.B0 false,vp9 false,opus false,  TypeError"
	if got := codecPage(t, ask, Options{Fetcher: inMode(t, "chromium162")}); got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
	// H.264 goes by the mode, the decoder of the computer, and what the page has of it.
	const h264 = `
		const c = { codec: "avc1.42001e" }, all = [];
		for (const more of [{}, { description: new Uint8Array(8) }]) all.push((await VideoDecoder.isConfigSupported({ ...c, ...more })).supported);
		out = all.join();`
	open := func(*mp4.Track, func(*yuv.Image) error) (VideoDecoder, error) { return nil, nil }
	for name, want := range map[string]string{"chromium162": "false,false", "googlechrome159": "false,true"} {
		if got := codecPage(t, h264, Options{Fetcher: inMode(t, name), VideoDecoder: open}); got != want {
			t.Errorf("%s: H.264 %s, want %s", name, got, want)
		}
	}
}

// Frames keep and change samples, and go into messages.
func TestVideoFrame(t *testing.T) {
	got := codecPage(t, `
		const bytes = new Uint8Array(4 * 2 * 4).map((_, i) => i * 8);
		const f = new VideoFrame(bytes, { format: "RGBX", codedWidth: 4, codedHeight: 2, timestamp: 5, rotation: 90, visibleRect: { x: 1, y: 0, width: 2, height: 2 } });
		const all = [[f.codedWidth, f.codedHeight, f.displayWidth, f.displayHeight, f.rotation, f.format].join(" ")];
		const b = new Uint8Array(f.allocationSize({ format: "BGRA" }));
		await f.copyTo(b, { format: "BGRA" });
		all.push([...b.subarray(0, 8)].join(" "));
		const c = structuredClone(f), m = structuredClone(f, { transfer: [f] });
		all.push([c.timestamp, m.rotation, f.format].join(" "));
		all.push(failure(() => structuredClone(f)), failure(() => history.pushState(m, "")), failure(() => new VideoFrame(bytes, { format: "I420", codedWidth: 0, codedHeight: 2, timestamp: 0 })));
		const x = new OffscreenCanvas(2, 2).getContext("2d");
		x.drawImage(m, 0, 0);
		all.push([...x.getImageData(0, 0, 1, 1).data].join(" "));
		const yuv = new VideoFrame(new Uint8Array([235, 235, 235, 235, 128, 128]), { format: "I420", codedWidth: 2, codedHeight: 2, timestamp: 0 });
		x.drawImage(yuv, 0, 0);
		all.push([...x.getImageData(0, 0, 1, 1).data].join(" "));
		out = all.join("|");`, Options{})
	const want = "2 2 2 2 90 RGBX|48 40 32 255 80 72 64 255|5 90 |" +
		"DataCloneError: Failed to execute 'structuredClone' on 'Window': A VideoFrame could not be cloned because it was closed.|" +
		"DataCloneError: Failed to execute 'pushState' on 'History': A VideoFrame cannot be serialized for storage.|" +
		"TypeError: Failed to construct 'VideoFrame': codedWidth must be nonzero.|160 168 176 255|255 255 255 255"
	if got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}

// Damaged chunks end in an error or in whole pictures.
func FuzzRawVideo(f *testing.F) {
	names := []string{"vp8", "vp09.00.10.08", "av01.0.04M.08"}
	all := codecVideos(f)
	for i, name := range names {
		s := all[name]
		f.Add(uint8(i), uint16(3), byte(255), s[1].data)
		f.Add(uint8(i), uint16(0), byte(0), s[1].data[:len(s[1].data)/2])
		f.Add(uint8(i), uint16(20), byte(7), s[0].data)
	}
	f.Fuzz(func(t *testing.T, kind uint8, at uint16, with byte, data []byte) {
		name := names[int(kind)%len(names)]
		n, _ := parseVideoName(name)
		show := func(im *yuv.Image) error {
			_, b, err := planar(im, im.Width, im.Height)
			if w, h := im.Width, im.Height; err == nil && len(b) != w*h+2*((w+1)/2)*((h+1)/2) {
				t.Fatalf("%d bytes for %d x %d", len(b), w, h)
			}
			return err
		}
		d := openTestVideo(name, show)
		defer d.Close()
		if err := d.DecodeAt(t.Context(), all[name][0].data, 0); err != nil {
			t.Fatal(err)
		}
		data = bytes.Clone(data)
		if len(data) > 0 {
			data[int(at)%len(data)] ^= with
		}
		isKeyChunk(n.codec, data)
		if d.DecodeAt(t.Context(), data, 1) == nil {
			_ = d.DecodeAt(t.Context(), all[name][1].data, 2)
		}
	})
}

// No samples, planes or names make it read outside of the bytes.
func FuzzFrameSamples(f *testing.F) {
	f.Add("I420", "bt709", make([]byte, 24), 0, 4, 16, 2, 20, 2, 0, 0, 4, 4)
	f.Add("NV12", "", make([]byte, 24), 0, 4, 16, 4, 0, 0, 2, 2, 2, 2)
	f.Add("I444AP10", "smpte170m", make([]byte, 128), 0, 8, 32, 8, 64, 8, 0, 0, 4, 4)
	f.Add("BGRX", "rgb", make([]byte, 64), -4, 16, 1<<62, 1<<62, 0, 0, 0, 3, 4, 4)
	f.Fuzz(func(t *testing.T, format, matrix string, b []byte, o0, s0, o1, s1, o2, s2, x, y, w, h int) {
		if w > 64 || h > 64 {
			return
		}
		s := frameSamples{format: format, b: b, planes: [][2]int{{o0, s0}, {o1, s1}, {o2, s2}}, r: image.Rect(x, y, x+w, y+h), matrix: matrix}
		if img := s.picture(true); img != nil && img.Rect.Size() != s.r.Size() {
			t.Fatal(img.Rect, s.r)
		}
	})
}

func FuzzVideoName(f *testing.F) {
	for _, s := range []string{"vp8", "vp09.00.10.08.01.01.01.01.00", "av01.0.04M.08.0.110.01.01.01.0", "avc1.42001e", "hvc1.1.6.L93.B0", "av01.0.0", "vp09....", "avc1.zzzzzz"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if n, ok := parseVideoName(s); ok && (n.codec == "" || n.colors != nil && len(n.colors) != 4) {
			t.Fatal(n)
		}
	})
}

// Pictures that aren't 4:2:0 of 8 bits, from streams that Chromium tests with
// (media/test/data). The sums are of what Chromium 162's VideoDecoder gives.
func TestVideoDecoderChroma(t *testing.T) {
	for _, c := range []struct{ file, name, want string }{
		{"../../vp9/soft/testdata/444.ivf", "vp09.01.10.08.03", "I444 384 bt709 915d4eb7dc7d 4c1d7f28c5f4 8a142f9b3d29 f2c40d6ad04a 5605041e2f8b ddcc55ab43f5 079d2bfd9acb ff563927d850 208 213 208"},
		{"../../vp9/soft/testdata/422.ivf", "vp09.01.10.08.02", "I422 384 bt709 60f9b9db3ef7 d1a060b6e1bb f6ea534f2222 9fccd03d7043 863b88cb2ae0 7161579ef8a2 3fb6eb680305 7f850f6a2233 38 44 49"},
		{"../../vp9/soft/testdata/422-10.ivf", "vp09.03.10.10.02", "I422P10 384 bt709 f63de6ee9e74 7ea9746fc745 11f38ac5e992 6b58cc319829 d43ba3a20a67 74598c83bed6 6b0e80081ab6 1553d172b0f2 33 42 44"},
		{"../../vp9/soft/testdata/420-12.ivf", "vp09.02.10.12", "I420P12 384 bt709 40c759f59e6d da78596c7dd7 346e902febd5 4666c621d7ea 64d556bfa434 37348d6dbe72 40 44 54"},
		{"../../vp9/soft/testdata/rgb.ivf", "vp09.01.10.08.03.01.13.00.01", "I444 384 null 2b07acf58e4d 255 255 0"},
		{"testdata/av1-444.ivf", "av01.1.04M.08", "I444 240 bt709 c9dd17e9d1ef 237 237 237"},
	} {
		var chunks []string
		for b := testFile(t, c.file)[32:]; len(b) > 12; {
			n := binary.LittleEndian.Uint32(b)
			chunks = append(chunks, base64.StdEncoding.EncodeToString(b[12:][:n]))
			b = b[12+n:]
		}
		list, _ := json.Marshal(chunks)
		got := codecPage(t, fmt.Sprintf(`
			const all = [];
			const d = new VideoDecoder({ error: (e) => all.push(e), output: (f) => all.push(f) });
			d.configure({ codec: %q });
			%s.forEach((c, i) => d.decode(new EncodedVideoChunk({ type: i ? "delta" : "key", timestamp: i, data: b64(c) })));
			await d.flush();
			const say = [all[0].format, all[0].codedWidth, all[0].colorSpace.matrix ?? "null"];
			for (const f of all) {
				const b = new Uint8Array(f.allocationSize());
				await f.copyTo(b);
				say.push(new Uint8Array(await crypto.subtle.digest("SHA-256", b)).toHex().slice(0, 12));
			}
			const x = new OffscreenCanvas(all[0].displayWidth, all[0].displayHeight).getContext("2d");
			x.drawImage(all[0], 0, 0);
			say.push(...x.getImageData(x.canvas.width / 2, x.canvas.height / 2, 1, 1).data.slice(0, 3));
			out = say.join(" ");`, c.name, list), Options{Fetcher: inMode(t, "chromium162")})
		if got != c.want {
			t.Errorf("%s: %s\nwant %s", c.file, got, c.want)
		}
	}
}

// planar takes pictures that are smaller than they say for damaged.
func TestPlanarShort(t *testing.T) {
	for _, wide := range []bool{false, true} {
		for _, tall := range []bool{false, true} {
			for _, depth := range []int{8, 10, 12} {
				var im yuv.Image
				im.Make(5, 3, depth, wide, tall)
				format, b, err := planar(&im, 8, 4)
				if err != nil {
					t.Fatal(err)
				}
				want := map[[2]bool]string{{false, false}: "I420", {false, true}: "I422"}[[2]bool{wide, tall}]
				if want == "" {
					want = "I444"
				}
				n := map[string]int{"I420": 48, "I422": 64, "I444": 96}[want]
				if depth > 8 {
					want, n = fmt.Sprintf("%sP%d", want, depth), 2*n
				}
				if format != want || len(b) != n {
					t.Errorf("%v %v %d: %s of %d bytes, want %s of %d", wide, tall, depth, format, len(b), want, n)
				}
				if _, _, err := planar(&im, 4, 4); err == nil {
					t.Error("a picture larger than its memory was taken")
				}
				im.CbCr = im.CbCr[:len(im.CbCr)-2*im.Stride/4]
				if _, _, err := planar(&im, 8, 4); err == nil {
					t.Errorf("%v %v %d: a picture without all its chroma was taken", wide, tall, depth)
				}
			}
		}
	}
}
