package content

import (
	"image"
	"math"
	"strings"
	"testing"

	"github.com/darianmavgo/puremedia/mp4"
)

// What VideoEncoder writes, VideoDecoder reads: colours, sizes, layers and what
// is said with the chunks.
func TestVideoEncoder(t *testing.T) {
	got := codecPage(t, `
		const all = [], say = (...x) => all.push(x.join(" "));
		const e = new VideoEncoder({ error: (e) => say("error", e.name, e.message), output: (c, m) => {
			say(c.type, c.timestamp, c.duration, JSON.stringify(m));
			if (m.decoderConfig) d.configure(m.decoderConfig);
			d.decode(c);
		} });
		const d = new VideoDecoder({ error: (e) => say("error", e.name, e.message), output: async (f) => {
			const w = f.codedWidth, h = f.codedHeight, b = new Uint8Array(4 * w * h);
			f.copyTo(b, { format: "RGBA" }).then(() => {
				const at = 4 * (w * (h >> 1) + (w >> 1)), want = [200, 40, 90];
				say("frame", f.timestamp, w, h, want.every((v, i) => Math.abs(b[at + i] - v) < 8));
				f.close();
			});
		} });
		const frame = (w, h, at) => {
			const b = new Uint8Array(4 * w * h);
			for (let i = 0; i < b.length; i += 4) b.set([200, 40, 90, 255], i);
			return new VideoFrame(b, { format: "RGBA", codedWidth: w, codedHeight: h, timestamp: at, duration: 5 });
		};
		e.configure({ codec: "vp8", width: 33, height: 21, scalabilityMode: "L1T2" });
		for (const [w, h, key] of [[33, 21], [33, 21], [66, 42], [11, 7, true]]) {
			const f = frame(w, h, all.length);
			e.encode(f, { keyFrame: key });
			f.close();
		}
		await e.flush();
		await d.flush();
		await new Promise((r) => setTimeout(r, 20));
		e.close();
		say(e.state);
		out = all.join("\n");`, Options{})
	keys, frames := strings.Count(got, "key "), strings.Count(got, "34 22 true")
	if keys != 2 || frames != 4 || strings.Count(got, "decoderConfig") != 1 || strings.Count(got, `"temporalLayerId":1`) != 1 || strings.Contains(got, "error") {
		t.Error(got)
	}
}

// What AudioEncoder writes, AudioDecoder reads.
func TestAudioEncoder(t *testing.T) {
	for _, c := range []string{"48000, 2, 20000", "44100, 1, 20000", "16000, 1, 60000", "8000, 2, 120000"} {
		got := codecPage(t, `
			const [rate, channels, long] = [`+c+`];
			const chunks = [], bad = [];
			let config, sum = 0, n = 0;
			const e = new AudioEncoder({ error: (e) => bad.push(e.message), output: (c, m) => { chunks.push(c); config ??= m.decoderConfig; } });
			e.configure({ codec: "opus", sampleRate: rate, numberOfChannels: channels, opus: { frameDuration: long } });
			const x = new Float32Array(rate * channels / 2);
			for (let i = 0; i < x.length; i++) x[i] = .5 * Math.sin(2 * Math.PI * 440 * Math.floor(i / channels) / rate);
			e.encode(new AudioData({ format: "f32", sampleRate: rate, numberOfChannels: channels, numberOfFrames: rate / 2, timestamp: 0, data: x }));
			await e.flush();
			const d = new AudioDecoder({ error: (e) => bad.push(e.message), output: (a) => {
				const b = new Float32Array(a.numberOfFrames);
				a.copyTo(b, { planeIndex: 0, format: "f32-planar" });
				for (const v of b) { sum += v * v; n++; }
			} });
			d.configure(config);
			for (const c of chunks) d.decode(c);
			await d.flush();
			out = [bad, Math.abs(chunks.length - Math.ceil((500000 + 6500) / long)) <= (rate === 44100 ? 2 : 0), Math.abs(Math.sqrt(sum / rate * (rate / 48000) * 2 ) - .3535) < .03, config.description.byteLength].join(" ");`, Options{})
		if got != " true true 19" {
			t.Errorf("%s: %q", c, got)
		}
	}
}

// Wrong configurations and input that doesn't fit end in the errors of Chromium.
func TestEncoderErrors(t *testing.T) {
	got := codecPage(t, `
		const all = [], say = (...x) => all.push(x.join(" "));
		const v = new VideoEncoder({ output() {}, error: (e) => say(e.name, e.message) });
		say(failure(() => v.encode(1)));
		v.configure({ codec: "vp8", width: 1 << 15, height: 4 });
		await v.flush().catch((e) => say("flush", e.name));
		say(v.state);
		const a = new AudioEncoder({ output() {}, error: (e) => say(e.name, e.message) });
		a.configure({ codec: "opus", sampleRate: 48000, numberOfChannels: 2 });
		a.encode(new AudioData({ format: "u8", sampleRate: 48000, numberOfChannels: 1, numberOfFrames: 2, timestamp: 0, data: new Uint8Array(2) }));
		await a.flush().catch((e) => say("flush", e.name));
		out = all.join("\n");`, Options{})
	want := strings.Join([]string{
		"TypeError: Failed to execute 'encode' on 'VideoEncoder': parameter 1 is not of type 'VideoFrame'.",
		"NotSupportedError Invalid width; expected range from 1 to 32767, received 32768.",
		"flush NotSupportedError",
		"closed",
		"EncodingError Input audio buffer is incompatible with codec parameters",
		"flush EncodingError",
	}, "\n")
	if got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}

// Colours come back as they were through the samples of each matrix.
func TestSplitColors(t *testing.T) {
	pic := image.NewRGBA(image.Rect(0, 0, 8, 1))
	copy(pic.Pix, []byte{0, 0, 0, 255, 255, 255, 255, 255, 255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 10, 200, 90, 255, 128, 128, 128, 255, 250, 240, 20, 255})
	for _, m := range []string{"bt709", "smpte170m", "bt2020-ncl"} {
		for _, full := range []bool{false, true} {
			b := make([]byte, 24)
			splitColors([3]plane[uint8]{{b, 8, 8, 1}, {b[8:], 8, 8, 1}, {b[16:], 8, 8, 1}}, pic, m, full)
			back := frameSamples{format: "I444", b: b, planes: [][2]int{{0, 8}, {8, 8}, {16, 8}}, r: pic.Rect, matrix: m, full: full}.picture(false)
			near := 5
			if !full { // libyuv's way back isn't exact
				near = 16
			}
			for i, v := range back.Pix {
				if d := int(v) - int(pic.Pix[i]); d < -near || d > near {
					t.Errorf("%s, full %v: pixel %d: %v, not %v", m, full, i/4, back.Pix[i/4*4:][:4], pic.Pix[i/4*4:][:4])
					break
				}
			}
		}
	}
}

// Samples that say more than they have never stop anything.
func FuzzEncoderFrame(f *testing.F) {
	for i := range 10 {
		f.Add(make([]byte, 300), uint8(i), 0, 16, 0, 0, 9, 7, 5, 4)
	}
	f.Fuzz(func(t *testing.T, b []byte, format uint8, at, stride, x, y, w, h, tw, th int) {
		all := []string{"I420", "I420A", "I422", "I444", "NV12", "RGBA", "BGRX", "I420P10", "I444AP12", "?"}
		if w > 64 || h > 64 || tw > 64 || th > 64 || x > 1<<30 || x < -1<<30 || y > 1<<30 || y < -1<<30 || w < -64 || h < -64 {
			return
		}
		at, stride = int(int32(at)), int(int32(stride))
		s := frameSamples{format: all[int(format)%len(all)], b: b, planes: [][2]int{{at, stride}, {at, stride}, {at, stride}, {at, stride}}, r: image.Rect(x, y, x+w, y+h)}
		if m := s.i420(tw, th, "bt709", true); m != nil && m.Rect.Size() != image.Pt(tw, th) {
			t.Error(m.Rect)
		}
	})
}

// Any sound can be written, and each packet is one that the decoder takes.
func FuzzSoundEncoder(f *testing.F) {
	f.Add(make([]byte, 5000), 44100, uint8(1), uint8(1), uint8(3), 64000)
	f.Add([]byte("\x00\x00\xc0\x7f\x00\x00\x80\x7f some sound"), 8000, uint8(2), uint8(6), uint8(2), 0)
	f.Fuzz(func(t *testing.T, b []byte, rate int, channels, parts, format uint8, bits int) {
		if rate < 3000 || rate > 768000 {
			return
		}
		a := soundAsk{rate: rate, channels: 1 + int(channels)%2, parts: 1 + int(parts)%6, bitrate: bits, complexity: 9}
		e, err := newSoundEncoder(a)
		if err != nil {
			t.Fatal(err)
		}
		d, err := newOpus(&mp4.Track{Channels: a.channels})
		if err != nil {
			t.Fatal(err)
		}
		say := func(m ...any) {
			out, err := d.Decode(m[1].([]byte))
			if err != nil || len(out) == 0 || len(out[0]) != a.parts*opusPart {
				t.Fatal(err, len(out))
			}
			if at := m[2].(float64); at < 0 || math.IsNaN(at) {
				t.Fatal(at)
			}
		}
		names := []string{"u8", "s16", "s32", "f32", "u8-planar", "s16-planar", "s32-planar", "f32-planar"}
		name := names[int(format)%len(names)]
		size := []int{1, 2, 4, 4}[int(format)%4]
		s := soundSamples{b, name, len(b) / size / a.channels, a.channels}
		if s.frames == 0 {
			return
		}
		for range 2 {
			if err := e.encode(s, 0, say); err != nil {
				t.Fatal(err)
			}
			if err := e.flush(say); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// VP9 and AV1 of each profile, with a fixed quantizer, in layers and after a change of
// size.
func TestVP9AndAV1Encoder(t *testing.T) {
	for _, c := range []struct{ config, input, want string }{
		{`codec: "vp09.00.10.08"`, "RGBA", "key delta delta key | I420 I420 I420 I420"},
		{`codec: "vp09.00.10.08", scalabilityMode: "L1T3"`, "RGBA", "key delta delta key | I420 I420 I420 I420"},
		{`codec: "vp09.00.10.08", bitrateMode: "quantizer"`, "RGBA", "key delta delta key | I420 I420 I420 I420"},
		{`codec: "vp09.01.10.08.03"`, "RGBA", "key delta delta key | I444 I444 I444 I444"},
		{`codec: "vp09.02.10.10"`, "RGBA", "key delta delta key | I420P10 I420P10 I420P10 I420P10"},
		{`codec: "vp09.03.10.10.03"`, "RGBA", "key delta delta key | I444P10 I444P10 I444P10 I444P10"},
		{`codec: "av01.0.04M.08"`, "RGBA", "key delta delta key | I420 I420 I420 I420"},
		{`codec: "av01.0.04M.08", scalabilityMode: "L1T3"`, "RGBA", "key delta delta key | I420 I420 I420 I420"},
		{`codec: "av01.0.04M.08", bitrateMode: "quantizer"`, "RGBA", "key delta delta key | I420 I420 I420 I420"},
		{`codec: "av01.1.04M.08"`, "RGBA", "key delta delta key | I444 I444 I444 I444"},
	} {
		got := codecPage(t, `
			const kinds = [], formats = [], bad = [];
			const e = new VideoEncoder({ error: (e) => bad.push(e.message), output: (c, m) => {
				kinds.push(c.type);
				if (m.decoderConfig) d.configure(m.decoderConfig);
				d.decode(c);
			} });
			const d = new VideoDecoder({ error: (e) => bad.push(e.message), output: async (f) => {
				formats.push(f.format);
				const r = f.visibleRect, b = new Uint8Array(4 * r.width * r.height), at = 4 * (r.width * (r.height >> 1) + (r.width >> 1));
				f.copyTo(b, { format: "RGBA" }).then(() => {
					if ([200, 40, 90].some((v, i) => Math.abs(b[at + i] - v) > 9)) bad.push(b.slice(at, at + 4).join());
					f.close();
				});
			} });
			const { supported } = await VideoEncoder.isConfigSupported({ width: 99, height: 50, `+c.config+` });
			if (!supported) bad.push("not supported");
			e.configure({ width: 99, height: 50, `+c.config+` });
			for (let n = 0; n < 4; n++) {
				const b = new Uint8Array(4 * 99 * 50);
				for (let i = 0; i < b.length; i += 4) b.set([200, 40, 90, 255], i);
				const f = new VideoFrame(b, { format: "`+c.input+`", codedWidth: 99, codedHeight: 50, timestamp: n * 1000 });
				if (n === 3) e.configure({ width: 120, height: 70, `+c.config+` });
				e.encode(f, { vp9: { quantizer: 40 }, av1: { quantizer: 40 } });
				f.close();
			}
			await e.flush();
			await d.flush();
			await new Promise((r) => setTimeout(r, 20));
			out = [...kinds, "|", ...formats, ...bad].join(" ");`, Options{})
		if got != c.want {
			t.Errorf("%s: %q, not %q", c.config, got, c.want)
		}
	}
	got := codecPage(t, `
		const all = [];
		for (const codec of ["vp09.01.10.08", "vp09.02.10.12", "vp09.02.10.08", "vp09.00.10.10", "vp9", "av01.0.04M.10", "av01.2.04M.08", "av01.2.04M.12", "av01.0.04M.08.1.111", "av01"]) await new Promise((r) => {
			new VideoEncoder({ output() {}, error: (e) => { all.push(e.name + " " + e.message); r(); } }).configure({ codec, width: 9, height: 9 });
		});
		out = all.join("\n");`, Options{})
	want := `OperationError Unsupported configuration parameters. (Only 4:4:4 subsampling is supported with VP9 profiles 1 and 3.)
OperationError Unsupported configuration parameters. (Only 10-bit depth is supported with VP9 profiles 2 and 3.)
OperationError Unsupported configuration parameters. (Only 10-bit depth is supported with VP9 profiles 2 and 3.)
OperationError Unsupported configuration parameters. (Only 8-bit depth is supported with VP9 profiles 0 and 1.)
NotSupportedError Unsupported codec type.
OperationError Unsupported configuration parameters. (Only 8-bit depth is supported for AV1 encoding.)
OperationError Unsupported codec profile. (Professional profile is unsupported.)
OperationError Unsupported configuration parameters. (Only 8-bit depth is supported for AV1 encoding.)
OperationError Unsupported configuration parameters. (Main profile only supports 4:2:0 subsampling.)
NotSupportedError Unsupported codec type.`
	if got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}
