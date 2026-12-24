package content

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Interfaces a page constructs itself; Airbnb and Spotify stopped at the first
// two of them.
func TestConstructors(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.com/a/", `<!doctype html><video></video><p id=p></p><script>
		const was = {}, throws = (f, name) => { try { f(); } catch (e) { return e.name === name; } return false; };
		const m = new MediaMetadata({ title: "t", artwork: [{ src: "x.png" }] });
		was.metadata = m.title === "t" && m.artist === "" && m.artwork[0].src === "https://example.com/a/x.png";
		const c = new TaskController({ priority: "background" });
		let from = ""; c.signal.addEventListener("prioritychange", (e) => { from = e.previousPriority; });
		c.setPriority("user-blocking");
		was.task = c instanceof AbortController && c.signal instanceof TaskSignal && c.signal.priority === "user-blocking" && from === "background";
		was.badPriority = throws(() => new TaskController({ priority: "x" }), "TypeError");
		const order = [];
		scheduler.postTask(() => order.push("b"), { priority: "background" });
		scheduler.postTask(() => order.push("v"));
		scheduler.postTask(() => order.push("u"), { priority: "user-blocking" });
		scheduler.postTask(() => order.push("never"), { signal: c.signal }).catch((e) => order.push(e.name));
		c.abort();
		const v = document.querySelector("video"), l = v.textTracks;
		l.addEventListener("addtrack", (e) => { was.added = e.track === l[0]; });
		const k = v.addTextTrack("captions", "English", "en"), q = new VTTCue(1, 2, "<b>hi</b>");
		k.addCue(q);
		was.track = v.textTracks === l && l.length === 1 && [...l][0] === k && k.cues.length === 1 && q.track === k && q.getCueAsHTML().textContent === "hi";
		k.removeCue(q); was.removed = k.cues.length === 0 && q.track === null;
		was.event = new RTCPeerConnectionIceEvent("icecandidate", { candidate: null, bubbles: true }).bubbles && new BlobEvent("x", { data: new Blob(["abc"]) }).data.size === 3;
		was.quota = new QuotaExceededError("full", { quota: 5 }).quota === 5 && new QuotaExceededError() instanceof DOMException && new QuotaExceededError().name === "QuotaExceededError";
		was.highlight = new Highlight(new Range(), new Range()).size === 2;
		was.recorder = typeof MediaRecorder === "function";
		was.illegal = throws(() => new TextTrack(), "TypeError") && throws(() => new Scheduler(), "TypeError");
		document.getElementById("p").autofocus = true; was.autofocus = document.getElementById("p").hasAttribute("autofocus");
	</script>`, Options{Settle: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.EvalConsole(`was.order = order.join() === "AbortError,u,v,b"; order + ":" + Object.keys(was).filter((k) => !was[k])`); err != nil || strings.Trim(got, `"`) != "AbortError,u,v,b:" || len(p.JSErrors) > 0 {
		t.Errorf("wrong: %s %v %v", got, err, p.JSErrors)
	}
}
