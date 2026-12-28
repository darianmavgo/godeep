package content

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/puremedia/webm"
)

// codecPage is a page whose script fills window.out, a string.
func codecPage(t *testing.T, script string, opt Options) string {
	t.Helper()
	opt.WallClock = true
	p, err := LoadHTMLWithOptions(t.Context(), "https://a.test/", `<!doctype html><script>
		window.out = "";
		const b64 = (s) => Uint8Array.fromBase64(s);
		const failure = (f) => { try { f(); return "none"; } catch (e) { return e.name + ": " + e.message; } };
		(async () => {`+script+`})().catch((e) => { out = "FAILED " + e + (e.stack || ""); });</script>`, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		p.Tick()
		got, err := p.EvalV8(t.Context(), "out")
		if err != nil {
			t.Fatal(err)
		}
		if got != "" {
			return got
		}
		if time.Now().After(end) {
			t.Fatalf("no answer: %v", p.Console)
		}
	}
}

// codecSounds are sounds in the formats of the player, by WebCodecs' names.
func codecSounds(t testing.TB) map[string]struct {
	track   *mp4.Track
	samples []mediaSample
} {
	t.Helper()
	type sound = struct {
		track   *mp4.Track
		samples []mediaSample
	}
	all := map[string]sound{}
	add := func(name string, track *mp4.Track, samples []mediaSample, err error) {
		if err != nil {
			t.Fatal(name, err)
		}
		all[name] = sound{track, samples[:min(len(samples), 30)]}
	}
	f, err := webm.Open(bytes.NewReader(beepWebM), int64(len(beepWebM)))
	if err != nil {
		t.Fatal(err)
	}
	for _, track := range f.Tracks {
		if track.Kind == "soun" {
			add("opus", track, samplesOf(track, beepWebM, f.Duration, 0), nil)
		}
	}
	track, samples, err := openOgg(beepOgg)
	add("vorbis", track, samples, err)
	track, samples, err = openFLAC(testFile(t, "../../flac/testdata/sfx.flac"))
	add("flac", track, samples, err)
	for name, file := range map[string]string{"mp4a.40.2": "testdata/beep-audio.mp4", "mp3": "testdata/beep-mp3.mp4"} {
		b := testFile(t, file)
		f, err := mp4.Open(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		add(name, f.Tracks[0], samplesOf(f.Tracks[0], b, f.Duration, 0), nil)
	}
	return all
}

// AudioDecoder gives what the player's decoder does, with the chunks' times.
func TestAudioDecoder(t *testing.T) {
	for name, s := range codecSounds(t) {
		d, rate, _, err := openSound(s.track)
		if err != nil {
			t.Fatal(name, err)
		}
		frames, power, last, skip, format := 0, 0.0, 0, 0, "f32-planar"
		if name == "opus" { // without what its encoder began with, and as Chromium's decoder has it
			skip, format = int(binary.LittleEndian.Uint16(s.track.Config[10:])), "f32"
		}
		var chunks []string
		for _, b := range s.samples {
			out, err := d.Decode(b.data)
			if err != nil {
				t.Fatal(name, err)
			}
			last = frames // the time goes on, whatever the chunks say
			frames += len(out[0]) - skip
			for _, v := range out[0][skip:] {
				power += float64(v) * float64(v)
			}
			skip = 0
			chunks = append(chunks, base64.StdEncoding.EncodeToString(b.data))
		}
		list, _ := json.Marshal(chunks)
		got := codecPage(t, fmt.Sprintf(`
			const config = { codec: %q, sampleRate: %d, numberOfChannels: %d, description: b64(%q) };
			if (!config.description.length) delete config.description;
			let frames = 0, power = 0, rate = 0, format = "", times = [];
			const d = new AudioDecoder({ error: (e) => { out = "error " + e; }, output: (a) => {
				const x = new Float32Array(a.numberOfFrames);
				a.copyTo(x, { planeIndex: 0, format: "f32-planar" });
				for (const v of x) power += v * v;
				frames += x.length; rate = a.sampleRate; format = a.format; times.push(a.timestamp);
				a.close();
			} });
			const can = (await AudioDecoder.isConfigSupported(config)).supported;
			d.configure(config);
			%s.forEach((c, i) => d.decode(new EncodedAudioChunk({ type: "key", timestamp: i * 1000, data: b64(c) })));
			await d.flush();
			out = [can, frames, rate, format, power.toFixed(1), d.decodeQueueSize, times.at(-1), d.state].join();`,
			name, s.track.Rate, s.track.Channels, base64.StdEncoding.EncodeToString(s.track.Config), list), Options{Fetcher: withAAC()})
		want := fmt.Sprintf("true,%d,%d,%s,%.1f,0,%d,configured", frames, int(decodedRate(d, rate)), format, power, int(float64(last)*1e6/decodedRate(d, rate)))
		if got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

// What a mode doesn't play, its AudioDecoder doesn't take.
func TestAudioDecoderModes(t *testing.T) {
	const ask = `
		const all = [];
		for (const codec of ["mp4a.40.2", "mp4a.40.5", "mp4a.69", "mp3", "opus", "vorbis", "flac", "pcm-s16", "pcm-f32", "ulaw", "1", "vp8", ""])
			all.push(codec + " " + await AudioDecoder.isConfigSupported({ codec, sampleRate: 48000, numberOfChannels: 2 }).then((r) => r.supported, (e) => e.name));
		out = all.join();`
	const rest = "mp4a.69 true,mp3 true,opus true,vorbis true,flac true,pcm-s16 true,pcm-f32 true,ulaw true,1 false,vp8 false, TypeError"
	for aac, f := range map[string]*fetch.Fetcher{"false": fetch.New(), "true": withAAC()} {
		if got, want := codecPage(t, ask, Options{Fetcher: f}), "mp4a.40.2 "+aac+",mp4a.40.5 "+aac+","+rest; got != want {
			t.Errorf("AAC %s: %s\nwant %s", aac, got, want)
		}
	}
}

// Plain numbers come out as they went in, or in the next larger format.
func TestAudioDecoderNumbers(t *testing.T) {
	got := codecPage(t, `
		const all = [];
		for (const [codec, ...bytes] of [["pcm-u8", 0, 128, 255, 192], ["pcm-s16", 0, 128, 255, 127], ["pcm-s24", 1, 2, 3, 253, 254, 255], ["pcm-f32", 0, 0, 0, 63, 0, 0, 128, 191], ["ulaw", 0, 255], ["alaw", 170, 85], ["pcm-s16", 1, 2, 3, 4, 5]]) {
			const d = new AudioDecoder({ error: (e) => all.push(e.message), output: (a) => {
				const size = a.allocationSize({ planeIndex: 0 }), T = { u8: Uint8Array, s16: Int16Array, s32: Int32Array, f32: Float32Array }[a.format];
				const x = new T(size / T.BYTES_PER_ELEMENT);
				a.copyTo(x, { planeIndex: 0 });
				all.push([codec, a.format, a.numberOfFrames, a.numberOfChannels, ...x].join(" "));
			} });
			d.configure({ codec, sampleRate: 8000, numberOfChannels: 2 });
			d.decode(new EncodedAudioChunk({ type: "key", timestamp: 0, data: new Uint8Array(bytes) }));
			await d.flush();
		}
		out = all.join("|");`, Options{})
	const want = "pcm-u8 u8 2 2 0 128 255 192|pcm-s16 s16 1 2 -32768 32767|pcm-s24 s32 1 2 50462976 -66304|pcm-f32 f32 1 2 0.5 -1|ulaw s16 1 2 -32124 0|alaw s16 1 2 32256 -8|pcm-s16 s16 1 2 513 1027"
	if got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}

// The states of a decoder, and what it says when it is used wrongly.
func TestAudioDecoderStates(t *testing.T) {
	got := codecPage(t, `
		const all = [], say = (...x) => all.push(x.join(" "));
		const make = () => new AudioDecoder({ output() {}, error: (e) => say("error", e.name, e.message) });
		const chunk = (type) => new EncodedAudioChunk({ type, timestamp: 0, data: new Uint8Array(4) });
		const pcm = { codec: "pcm-s16", sampleRate: 8000, numberOfChannels: 1 };
		const d = make();
		say(d.state, failure(() => d.decode(chunk("key"))));
		await d.flush().catch((e) => say("flush", e.name));
		d.reset();
		d.configure(pcm);
		say(d.state, failure(() => d.decode(chunk("delta"))));
		d.decode(chunk("key"));
		const f = d.flush().catch((e) => say("flush", e.name, e.message));
		d.reset();
		await f;
		say(d.state, d.decodeQueueSize);
		d.configure(pcm);
		await d.flush();
		d.close();
		say(d.state, failure(() => d.configure(pcm)), failure(() => d.close()));
		const e = make();
		e.configure({ ...pcm, codec: "flac" });
		await e.flush().catch((x) => say("flush", x.name));
		say(e.state);
		say(failure(() => make().configure({ ...pcm, numberOfChannels: 0 })));
		let events = 0;
		const q = make();
		q.ondequeue = () => events++;
		q.configure(pcm);
		q.decode(chunk("key"));
		await q.flush();
		await new Promise((r) => setTimeout(r, 20));
		say("events", events);
		out = all.join("\n");`, Options{})
	want := strings.Join([]string{
		"unconfigured InvalidStateError: Failed to execute 'decode' on 'AudioDecoder': Cannot call 'decode' on an unconfigured codec.",
		"flush InvalidStateError",
		"configured DataError: Failed to execute 'decode' on 'AudioDecoder': A key frame is required after configure() or flush().",
		"flush AbortError Aborted due to reset()",
		"unconfigured 0",
		"closed InvalidStateError: Failed to execute 'configure' on 'AudioDecoder': Cannot call 'decode' on a closed codec. InvalidStateError: Failed to execute 'close' on 'AudioDecoder': Cannot call 'close' on a closed codec.",
		"error NotSupportedError Invalid config; description is required.",
		"flush NotSupportedError",
		"closed",
		"TypeError: Failed to execute 'configure' on 'AudioDecoder': Invalid channel count; channel count must be non-zero, received 0.",
		"events 1",
	}, "\n")
	if got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}

func TestAudioData(t *testing.T) {
	got := codecPage(t, `
		const all = [], say = (...x) => all.push(x.join(" "));
		const init = { format: "s16", sampleRate: 8000, numberOfFrames: 3, numberOfChannels: 2, timestamp: -5, data: new Int16Array([1, 2, 3, 4, 5, 6]) };
		const a = new AudioData(init);
		say(a.timestamp, a.duration, a.allocationSize({ planeIndex: 0 }), a.allocationSize({ planeIndex: 1, format: "f32-planar", frameOffset: 1 }));
		const x = new Int16Array(2);
		a.copyTo(x, { planeIndex: 1, format: "s16-planar", frameOffset: 1 });
		say(...x);
		say(failure(() => a.copyTo(x, { planeIndex: 1 })));
		say(failure(() => a.copyTo(x, { planeIndex: 0 })));
		say(failure(() => a.copyTo(x, { planeIndex: 0, frameOffset: 3 })));
		const c = structuredClone(a), b = a.clone();
		const m = structuredClone(a, { transfer: [a] });
		say(a.format, a.numberOfFrames, c.numberOfFrames, b.numberOfFrames, m.numberOfFrames, m.timestamp);
		say(failure(() => a.clone()), failure(() => structuredClone(a)));
		say(failure(() => new AudioData({ ...init, numberOfFrames: 4 })));
		const buffer = new ArrayBuffer(12);
		new AudioData({ ...init, data: buffer, transfer: [buffer] });
		say(buffer.byteLength, String(b));
		out = all.join("\n");`, Options{})
	want := strings.Join([]string{
		"-5 375 12 8", "4 6",
		"RangeError: Failed to execute 'copyTo' on 'AudioData': Invalid planeIndex.",
		"RangeError: Failed to execute 'copyTo' on 'AudioData': destination is not large enough.",
		"RangeError: Failed to execute 'copyTo' on 'AudioData': Frame offset exceeds total frames (3 >= 3).",
		" 0 3 3 3 -5",
		"InvalidStateError: Failed to execute 'clone' on 'AudioData': Cannot clone closed AudioData. DataCloneError: Failed to execute 'structuredClone' on 'Window': AudioData could not be cloned because it was closed.",
		"TypeError: Failed to construct 'AudioData': data is too small: needs 16 bytes, received 12.",
		"0 [object AudioData]",
	}, "\n")
	if got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}

// Damaged chunks and descriptions end in an error, or in sound.
func FuzzRawSound(f *testing.F) {
	names := []string{"opus", "vorbis", "flac", "mp3", "mp4a.40.2"}
	all := codecSounds(f)
	for i, name := range names {
		s := all[name]
		f.Add(uint8(i), uint8(s.track.Channels), s.track.Config, s.samples[len(s.samples)/2].data)
		f.Add(uint8(i), uint8(6), s.track.Config[:len(s.track.Config)/2], s.samples[0].data[:len(s.samples[0].data)/2])
		f.Add(uint8(i), uint8(2), []byte{}, []byte{})
	}
	kinds := []string{"opus", "vorbis", "flac", "mp3", "aac", "pcm-u8", "pcm-s16", "pcm-s24", "pcm-s32", "pcm-f32", "ulaw", "alaw"}
	f.Fuzz(func(t *testing.T, kind, channels uint8, config, data []byte) {
		d, err := openRawSound(codecConfig{"sound", kinds[int(kind)%len(kinds)], 48000, int(channels)%32 + 1, config}, func(...any) {})
		if err != nil {
			return
		}
		for range 3 {
			out, err := d.sound(data)
			if err != nil {
				return
			}
			size := map[string]int{"u8": 1, "s16": 2}[out.format]
			if size == 0 {
				size = 4
			}
			if len(out.data) != out.frames*out.channels*size {
				t.Fatalf("%d bytes for %d frames of %d channels, %s", len(out.data), out.frames, out.channels, out.format)
			}
			if out.format == "f32-planar" && out.frames > 0 && (out.rate <= 0 || math.IsNaN(float64(out.rate))) {
				t.Fatalf("%d Hz", out.rate)
			}
		}
	})
}
