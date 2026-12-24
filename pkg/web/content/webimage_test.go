package content

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

// decoderFiles are pictures as scripts: gif has a red and a blue one, which
// stay for 50 and 70 ms, and plays 3 times; png and jpeg are 4 by 2 of gray.
func decoderFiles(t testing.TB) (script string, files map[string][]byte) {
	t.Helper()
	files = map[string][]byte{}
	colors := color.Palette{color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255}}
	g := &gif.GIF{LoopCount: 2, Delay: []int{5, 7}}
	for i := range 2 {
		p := image.NewPaletted(image.Rect(0, 0, 3, 2), colors)
		for k := range p.Pix {
			p.Pix[k] = uint8(i)
		}
		g.Image = append(g.Image, p)
	}
	gray := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for i := range gray.Pix {
		gray.Pix[i] = 128 | uint8(i%4/3*127)
	}
	for name, write := range map[string]func(*bytes.Buffer) error{
		"gif":  func(b *bytes.Buffer) error { return gif.EncodeAll(b, g) },
		"png":  func(b *bytes.Buffer) error { return png.Encode(b, gray) },
		"jpeg": func(b *bytes.Buffer) error { return jpeg.Encode(b, gray, nil) },
	} {
		var b bytes.Buffer
		if err := write(&b); err != nil {
			t.Fatal(err)
		}
		files[name] = b.Bytes()
		script += "const " + name + " = Uint8Array.from(atob('" + base64.StdEncoding.EncodeToString(b.Bytes()) + "'), (c) => c.charCodeAt(0));\n"
	}
	return script, files
}

func TestImageDecoder(t *testing.T) {
	files, _ := decoderFiles(t)
	got := codecPage(t, files+`
		const all = [], bad = (e) => e.name + ": " + e.message;
		const show = async (d, i) => {
			try {
				const { image: f, complete } = await d.decode({ frameIndex: i }), b = new Uint8Array(f.allocationSize());
				await f.copyTo(b);
				const s = [complete, f.format, f.codedWidth + "x" + f.codedHeight, f.timestamp, f.duration, b.length, b[0], b[1], b[2]].join(" ");
				f.close();
				return s;
			} catch (e) { return bad(e); }
		};
		let d = new ImageDecoder({ data: gif, type: "image/GIF" });
		await d.tracks.ready;
		const t = d.tracks.selectedTrack;
		all.push([d.type, d.complete, d.tracks.length, d.tracks.selectedIndex, t === d.tracks[0], t.frameCount, t.animated, t.repetitionCount].join(" "));
		all.push(...await Promise.all([show(d, 1), show(d, 0), show(d, 2)]));
		const late = show(d, 0);
		d.reset();
		all.push(await late);
		t.selected = false;
		all.push(d.tracks.selectedIndex + " " + await show(d, 0));
		t.selected = true;
		all.push(await show(d, 0));
		d.close();
		all.push(d.tracks.length + " " + JSON.stringify(d.type) + " " + await show(d, 0));

		// In parts: the first picture is there before the file is.
		let to;
		const cut = gif.length - 5;
		d = new ImageDecoder({ data: new ReadableStream({ start(c) { to = c; } }), type: "image/gif" });
		to.enqueue(gif.subarray(0, cut));
		all.push(await show(d, 0) + " " + d.complete + " " + d.tracks[0].frameCount);
		const second = show(d, 1);
		to.enqueue(gif.subarray(cut));
		to.close();
		await d.completed;
		all.push(await second, d.complete + " " + d.tracks[0].frameCount);

		all.push(await show(new ImageDecoder({ data: png, type: "image/png" }), 0));
		all.push(await show(new ImageDecoder({ data: jpeg, type: "image/jpeg" }), 0));
		all.push(await show(new ImageDecoder({ data: png, type: "image/jpeg" }), 0));
		all.push(await show(new ImageDecoder({ data: png, type: "image/x-icon" }), 0));
		all.push(failure(() => new ImageDecoder({ data: new Uint8Array(0), type: "image/png" })));
		all.push(await ImageDecoder.isTypeSupported("image/webp") + " " + await ImageDecoder.isTypeSupported("image/svg+xml"));
		out = all.join("\n");`, Options{})
	const want = "image/gif true 1 0 true 2 true 2\n" +
		"true BGRX 3x2 50000 70000 24 255 0 0\ntrue BGRX 3x2 0 50000 24 0 0 255\n" +
		"RangeError: The frame index provided (2) is outside the range [0, 2).\n" +
		"AbortError: Aborted by reset.\n-1 InvalidStateError: No selected track.\ntrue BGRX 3x2 0 50000 24 0 0 255\n" +
		"0 \"\" InvalidStateError: The decoder has been closed.\n" +
		"true BGRX 3x2 0 50000 24 0 0 255 false 1\ntrue BGRX 3x2 50000 70000 24 255 0 0\ntrue 2\n" +
		"true BGRX 4x2 0  32 128 128 128\ntrue I420 4x2 0  12 128 128 128\n" +
		"EncodingError: Failed to decode frame at index 0\n" +
		"NotSupportedError: The provided image type (image/x-icon) is not supported\n" +
		"TypeError: Failed to construct 'ImageDecoder': No image data provided\ntrue false"
	if got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}

// Damaged and cut off files end in an error or in a whole picture.
func TestImageDecoderDamaged(t *testing.T) {
	_, files := decoderFiles(t)
	files["avif"] = []byte("\x00\x00\x00\x18ftypavif\x00\x00\x00\x00avifmif1\x00\x00\x00\x20meta\xff\xff\xff\xff")
	files["webp"] = []byte("RIFF\x40\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x02\x00\x00\x00\xff\xff\xff\xff\xff\xffANMF\xff\xff\xff\xff")
	for kind, b := range files {
		try := func(b []byte, done bool) {
			f := &pictureFile{kind: kind, how: -1, b: b, done: done}
			f.look()
			for i := range min(f.frames, 3) {
				o, err := f.show(i)
				if err == nil && (o.size.X <= 0 || o.size.Y <= 0 || len(o.data) == 0) {
					t.Fatal(kind, len(b), "an empty picture")
				}
			}
		}
		for i := range b {
			try(b[:i], i%2 == 0)
			for _, x := range []byte{0xff, 0x80, 1} {
				c := bytes.Clone(b)
				if c[i] ^= x; i < 30 && kind != "webp" && kind != "avif" && c[i] > 64 {
					continue // only the size grows, which takes long
				}
				try(c, true)
			}
		}
	}
}
