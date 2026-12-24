package content

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// A worker makes a MediaSource, fills it and hands it to the page, which plays
// it. The page's side and the worker's agree on how long it is and what is
// there, a handle can be sent and played only once, and the worker hears that
// the element lets go of it.
func TestMediaSourceInWorker(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", strings.Replace(`<video id=v muted width=160 height=90></video><video id=v2></video><script>
		const said = [], v = document.getElementById("v"), v2 = document.getElementById("v2");
		let from = {}, handle;
		const again = () => { try { w.postMessage(handle, [handle]); return "sent" } catch (e) { return e.name + ": " + e.message.replace(/.*'Worker': /, "") } };
		const w = new Worker(URL.createObjectURL(new Blob(["(" + (() => {
			const file = Uint8Array.from(atob("FILE"), (c) => c.charCodeAt(0));
			const ms = new MediaSource(), h = ms.handle;
			const tell = (what) => postMessage({ what, state: ms.readyState, duration: ms.duration, end: sb && ms.sourceBuffers.length && sb.buffered.length ? sb.buffered.end(0) : 0 });
			let sb;
			onmessage = (e) => { if (e.data.duration) { sb.remove(e.data.duration, Infinity); sb.addEventListener("updateend", () => { ms.duration = e.data.duration; ms.endOfStream(); tell("cut"); }, { once: true }); } };
			ms.onsourceclose = () => tell("closed");
			ms.onsourceopen = () => {
				if (sb) return;
				sb = ms.addSourceBuffer('video/webm; codecs="av01.0.00M.08, opus"');
				let at = 0;
				const next = () => {
					if (at < file.length) { sb.appendBuffer(file.subarray(at, at += 9000)); return; }
					sb.removeEventListener("updateend", next);
					ms.endOfStream();
					tell("all");
				};
				sb.addEventListener("updateend", next);
				next();
			};
			let no = "";
			try { postMessage(h); } catch (e) { no = e.name; }
			postMessage({ what: "handle", h, no, same: h === ms.handle }, [h]);
			try { postMessage(0, [h]); } catch (e) { postMessage({ what: "twice", no: e.name }); }
		}) + ")()"])));
		w.onerror = (e) => said.push(e.message);
		w.onmessage = ({ data }) => {
			said.push(data.what);
			from[data.what] = data;
			if (data.what !== "handle") return;
			handle = data.h;
			v.srcObject = handle;
			v.play().catch((e) => said.push(e.name));
		};
		v.onerror = () => said.push(v.error.message);
	</script>`, "FILE", base64.StdEncoding.EncodeToString(beepWebM), 1), Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	until := func(js string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
			p.Tick()
			got, err := p.EvalV8(t.Context(), "String("+js+")")
			if err != nil {
				t.Fatal(err)
			}
			if got == "true" {
				return
			}
			if time.Now().After(end) {
				state, _ := p.EvalV8(t.Context(), `said.join() + " at " + v.currentTime + " of " + v.duration + ", readyState " + v.readyState + " " + JSON.stringify(from)`)
				t.Fatalf("%s: %s", js, state)
			}
		}
	}
	until(`v.currentTime > 0.3 && v.videoWidth === 160`)
	until(`from.all?.state === "ended" && from.all.duration === v.duration && from.all.end > 3.9`)
	until(`from.handle.no === "DataCloneError" && from.handle.same && handle instanceof MediaSourceHandle && !("handle" in MediaSource.prototype) && from.twice.no === "DataCloneError"`)
	until(`v.srcObject === handle && v.currentSrc === "" && v.seekable.end(0) === v.duration`)
	until(`again() === "DataCloneError: MediaSourceHandle at index 0 has been used as srcObject of media element already, and cannot be transferred."`)

	// It plays in one element only.
	until(`(v2.srcObject = handle) === v2.srcObject`)
	until(`v2.error?.code === 4 && v2.networkState === 3 && !v.error`)

	// The worker makes it shorter than where the element is.
	until(`(v.pause(), v.currentTime = 3, true)`)
	until(`!v.seeking`)
	until(`(w.postMessage({ duration: 2 }), true)`)
	until(`from.cut?.state === "ended" && v.duration === from.cut.duration && v.currentTime < 2.2`)

	until(`(v.srcObject = null, v.readyState === 0 && v.srcObject === null)`)
	until(`from.closed?.state === "closed" && String(from.closed.duration) === "NaN"`)
	until(`said.join() === "handle,twice,all,cut,closed"`)
	if n := len(p.mediaEls.players); n != 0 {
		t.Error(n, " players are left")
	}
}
