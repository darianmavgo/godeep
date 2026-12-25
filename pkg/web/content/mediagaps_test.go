package content

import "testing"

// A src of another namespace is none, a track's first file is the one that was
// set by the time it loads, and what has data says that it plays after an error,
// all as in Chromium 162.
func TestMediaSmallThings(t *testing.T) {
	got := runClearKey(t, `
	(async () => {
		const v = document.createElement("video");
		document.body.append(v);
		v.onloadstart = () => L("loadstart");
		v.setAttributeNS("bogus", "src", "");
		const e = document.createElement("track");
		v.append(e);
		e.track.mode = "showing";
		e.onerror = () => L("error", e.readyState);
		const loaded = wait(e, "load");
		e.src = "data:text/vtt,WEBVTT%0A%0A00:00.000 --> 00:01.000%0Afoo";
		await loaded;
		L(e.readyState, e.track.cues.length);

		const w = document.createElement("video"), ms = new MediaSource();
		w.muted = true;
		w.src = URL.createObjectURL(ms);
		await wait(ms, "sourceopen");
		ms.addSourceBuffer('video/webm; codecs="vp8"').appendBuffer(file("`+b64(vp8WebM)+`"));
		await wait(w, "canplay");
		ms.endOfStream("decode");
		await wait(w, "error");
		w.onplaying = () => L("playing");
		for (let i = 0; i < 2; i++) {
			const playing = wait(w, "playing");
			await w.play();
			await playing;
			await w.play();
			w.pause();
			await wait(w, "pause");
		}
		L(w.error.code, w.readyState, w.currentTime);
		L("done");
	})().catch((e) => { L(e.stack); L("done"); });`)
	if want := "2 1\nplaying\nplaying\n3 4 0\ndone"; got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// A video shows what is drawn on a canvas that it gets as a stream, and is ready
// with the first picture that is drawn, not before; what the objects of WebCodecs
// say when they aren't their own. The answers are Chromium 162's.
func TestCanvasInVideo(t *testing.T) {
	got := runClearKey(t, `
	(async () => {
		const c = document.createElement("canvas"), x = c.getContext("2d"), v = document.createElement("video"), sleep = (n) => new Promise((r) => setTimeout(r, n));
		c.width = 40; c.height = 30;
		x.fillStyle = "red"; x.fillRect(0, 0, 40, 30);
		await sleep(80);
		v.muted = true;
		for (const e of ["loadedmetadata", "canplay", "playing", "canplaythrough"]) v.addEventListener(e, () => L(e, v.readyState, v.videoWidth));
		v.srcObject = c.captureStream();
		const plays = v.play();
		await sleep(80);
		L("waits", v.readyState, v.duration);
		x.fillStyle = "lime"; x.fillRect(0, 0, 40, 30);
		const through = wait(v, "canplaythrough");
		await plays;
		await through;
		const d = document.createElement("canvas").getContext("2d");
		d.drawImage(v, 0, 0);
		L([...d.getImageData(5, 5, 1, 1).data]);
		const get = (C, k) => Object.getOwnPropertyDescriptor(C.prototype, k).get;
		await err("completed", () => get(ImageDecoder, "completed").call({}));
		await err("format", () => get(VideoFrame, "format").call({}));
		await err("flush", () => VideoDecoder.prototype.flush.call({}));
		L(ImageDecoder.prototype.decode.length, VideoFrame.prototype.copyTo.length, get(VideoFrame, "format").name, String(VideoFrame.prototype.clone));
		L("done");
	})().catch((e) => { L(e.stack); L("done"); });`)
	const want = `waits 0 NaN
loadedmetadata 4 40
canplay 4 40
playing 4 40
canplaythrough 4 40
0,255,0,255
completed TypeError: Failed to read the 'completed' property from 'ImageDecoder': Illegal invocation
format TypeError: Illegal invocation
flush TypeError: Failed to execute 'flush' on 'VideoDecoder': Illegal invocation
0 1 get format function clone() { [native code] }
done`
	if got != want {
		t.Errorf("got\n%s", got)
	}
}

func TestHEVCNames(t *testing.T) {
	for c, want := range map[string]bool{
		"hvc1.1.6.L93.B0": true, "hev1.2.4.L120.B0": true, "hvc1.A1.6.H153": true, "hvc1.0.2.L93": true,
		"hvc1.C99.6FFFFFF.L93": false, "hvc1.1": false, "hvc1.1.6.93": false, "hvc1.12.0.L93": false, "hvc1..6.L93": false,
		"hvc1.1.6.": false, "hvc1.1.6.L256": false, "hvc1.1.6.L93.100": false, "hvc1.1.x.L93": false, "hvc1.1.6.L93.0.0.0.0.0.0.0": false,
	} {
		if _, got := parseVideoName(c); got != want {
			t.Errorf("%s: %v", c, got)
		}
	}
}
