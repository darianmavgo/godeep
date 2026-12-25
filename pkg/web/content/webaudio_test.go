package content

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// waveFile is a WAV file of 16 bits.
func waveFile(rate, channels int, samples []int16) []byte {
	le := binary.LittleEndian
	b := append([]byte("RIFF\x00\x00\x00\x00WAVEfmt "), 16, 0, 0, 0, 1, 0, byte(channels), 0)
	b = le.AppendUint32(b, uint32(rate))
	b = le.AppendUint32(b, uint32(rate*channels*2))
	b = le.AppendUint16(b, uint16(channels*2))
	b = le.AppendUint16(b, 16)
	b = le.AppendUint32(append(b, "data"...), uint32(2*len(samples)))
	for _, s := range samples {
		b = le.AppendUint16(b, uint16(s))
	}
	le.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

// audioPage runs an async script and returns what it returns.
func audioPage(t *testing.T, script string) string {
	t.Helper()
	html := `<!DOCTYPE html><script>window.said = ""; (async () => {` + script + `})().then((v) => { said = "= " + v; }, (e) => { said = "= " + e.name + ": " + e.message; });</script>`
	p, err := LoadHTMLWithOptions(t.Context(), "https://a.test/", html, Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for wait := 10 * time.Millisecond; wait < 20*time.Second; wait += wait / 8 {
		for range 5 {
			p.Tick()
			time.Sleep(wait / 5)
		}
		if v, _ := p.EvalV8(t.Context(), "said"); fmt.Sprint(v) != "" {
			return strings.TrimPrefix(fmt.Sprint(v), "= ")
		}
	}
	t.Fatal("the script didn't end")
	return ""
}

func TestOfflineAudioContext(t *testing.T) {
	got := audioPage(t, `
		const c = new OfflineAudioContext(2, 512, 48000), s = c.createConstantSource(), g = new GainNode(c, { gain: 0.5 }), l = [];
		s.onended = () => l.push("ended"); c.onstatechange = () => l.push(c.state);
		s.connect(g).connect(c.destination); s.start(); s.stop(256 / 48000);
		const at = c.suspend(128 / 48000).then(() => { l.push(c.currentTime * 48000); g.gain.value = 0.25; return c.resume(); });
		const b = await c.startRendering(); await at; await new Promise((r) => setTimeout(r, 50));
		const d = b.getChannelData(1);
		return [b.length, d[0], d[127], d[128], d[255], d[256], l].join();`)
	if want := "512,0.5,0.5,0.25,0.25,0,running,128,running,running,ended,closed"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestDecodeAudioData(t *testing.T) {
	file := func(b []byte) string {
		return `Uint8Array.from(atob("` + base64.StdEncoding.EncodeToString(b) + `"), (c) => c.charCodeAt(0)).buffer`
	}
	nine := make([]int16, 9*4)
	for i := range nine {
		nine[i] = int16(i%9) * 1000
	}
	for _, k := range []struct {
		name string
		b    []byte
		want string
	}{
		{"loudest", waveFile(48000, 1, []int16{32767, -32768, 0, 0}), "1,4,1,-1"},
		{"four channels", waveFile(48000, 4, []int16{0, 16384, -32768, 32767}), "4,1,0"},
		{"nine channels", waveFile(48000, 9, nine), "9,4,0,0"},
		{"nothing", nil, "EncodingError: Unable to decode audio data"},
		{"cut short", waveFile(48000, 1, nil)[:30], "EncodingError: Unable to decode audio data"},
	} {
		got := audioPage(t, `const b = await new OfflineAudioContext(1, 1, 48000).decodeAudioData(`+file(k.b)+`); return [b.numberOfChannels, b.length, ...b.getChannelData(0).slice(0, 2)].join();`)
		if got != k.want {
			t.Errorf("%s: %s, want %s", k.name, got, k.want)
		}
	}
}

// Damaged files give an error or some sound, and never a panic: decodeWhole
// would hide one, wholeSound doesn't.
func TestWholeSoundOfDamagedFiles(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	samples := make([]int16, 2000)
	for i := range samples {
		samples[i] = int16(8000 * math.Sin(float64(i)/9))
	}
	p, err := LoadHTMLWithOptions(t.Context(), "https://a.test/", "<p>", Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	good := waveFile(44100, 2, samples)
	mp3 := append([]byte{0xff, 0xfb, 0x90, 0x64}, make([]byte, 1200)...) // frames of nothing
	copy(mp3[417:], mp3[:4])
	copy(mp3[834:], mp3[:4])
	copy(mp3[36:], "Info\x00\x00\x00\x0f\xff\xff\xff\xff\xff\xff\xff\xff")
	copy(mp3[156:], "LAME")
	for _, from := range [][]byte{good, mp3, append([]byte("OggS"), good...), append([]byte("\x1aE\xdf\xa3"), good...), append([]byte("\x00\x00\x00\x18ftyp"), good...)} {
		for range 300 {
			b := append([]byte(nil), from[:len(from)-r.IntN(len(from)/2)]...)
			for range 1 + r.IntN(8) {
				b[r.IntN(min(len(b), 200))] = byte(r.Uint32())
			}
			_, _, _ = p.wholeSound(t.Context(), b)
		}
	}
}

func TestAudioWorklet(t *testing.T) {
	const module = `registerProcessor("half", class extends AudioWorkletProcessor {
		static get parameterDescriptors() { return [{ name: "by", defaultValue: 0.5 }]; }
		constructor(o) { super(); this.port.postMessage([o.processorOptions.a, sampleRate, typeof window, typeof setTimeout]); }
		process([i], [o], { by }) { o.forEach((c, n) => c.forEach((_, k) => { c[k] = (i[n]?.[k] ?? 0) * by[0] + currentFrame; })); if (currentFrame >= 256) throw new Error("enough"); return true; }
	});`
	got := audioPage(t, `
		const c = new OfflineAudioContext(1, 512, 48000), l = [];
		await c.audioWorklet.addModule(URL.createObjectURL(new Blob([`+"`"+module+"`"+`], { type: "text/javascript" })));
		const n = new AudioWorkletNode(c, "half", { processorOptions: { a: 7 } }), s = c.createConstantSource();
		n.port.onmessage = (e) => l.push(...e.data); n.onprocessorerror = (e) => l.push(e.message);
		s.start(); s.connect(n).connect(c.destination);
		const d = (await c.startRendering()).getChannelData(0);
		await new Promise((r) => setTimeout(r, 100));
		return [n.parameters.get("by").value, d[0], d[128], d[256], ...l].join();`)
	if want := "0.5,0.5,128.5,0,7,48000,undefined,undefined,Uncaught Error: enough"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	got = audioPage(t, `const c = new OfflineAudioContext(1, 128, 48000);
		await c.audioWorklet.addModule("data:text/javascript,let 3").catch((e) => { window.first = e.name; });
		try { new AudioWorkletNode(c, "none"); } catch (e) { return first + " " + e.name; }`)
	if want := "SyntaxError InvalidStateError"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// The sound of a media element goes to the graph, and to no device.
func TestMediaElementIntoGraph(t *testing.T) {
	samples := make([]int16, 48000)
	for i := range samples {
		samples[i] = 16384
	}
	got := audioPage(t, `
		const c = new AudioContext(), a = new Audio(), an = c.createAnalyser(), f = new Float32Array(an.fftSize);
		c.createMediaElementSource(a).connect(an);
		a.loop = true; a.src = "data:audio/wav;base64,`+base64.StdEncoding.EncodeToString(waveFile(48000, 1, samples))+`";
		c.resume(); a.play().catch(() => {});
		const level = async (want) => { for (let i = 0; i < 100; i++) { await new Promise((r) => setTimeout(r, 20)); an.getFloatTimeDomainData(f); if (Math.abs(f.at(-1) - want) < 0.01) return want; } return "not " + want + " but " + f.at(-1); };
		const l = [c.state, await level(0.5)]; a.volume = 0.5; l.push(await level(0.25)); a.pause(); l.push(await level(0));
		await c.close(); return l.join();`)
	if !strings.HasSuffix(got, ",0.5,0.25,0") {
		t.Errorf("%s, want 0.5, 0.25 and 0", got)
	}
}
