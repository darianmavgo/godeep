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
