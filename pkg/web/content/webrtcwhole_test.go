package content

import (
	"context"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// Two connections find each other by whole descriptions, without the candidates
// one by one: localDescription has them once they are gathered, by names only.
func TestWebRTCWholeDescriptions(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "http://page.example/", `<!doctype html><body><script>
	const a = new RTCPeerConnection(), b = new RTCPeerConnection(), out = {};
	const heard = new AudioContext().createMediaStreamDestination().stream;
	a.addTrack(heard.getAudioTracks()[0], heard);
	b.ontrack = (e) => out.track = e.track.kind + e.streams.length;
	const ch = a.createDataChannel("x");
	ch.onopen = () => ch.send("hello");
	b.ondatachannel = (e) => e.channel.onmessage = async (m) => {
		out.got = m.data;
		out.stats = [...(await b.getStats()).values()].filter((s) => /candidate$/.test(s.type) && s.ip).length;
	};
	const full = (pc) => pc.iceGatheringState === "complete" ? 0 : new Promise((r) => pc.addEventListener("icegatheringstatechange", () => pc.iceGatheringState === "complete" && r()));
	const cands = (pc) => (pc.localDescription.sdp.match(/^a=candidate.*$/mg) || []);
	(async () => {
		await a.setLocalDescription(await a.createOffer()); await full(a);
		await b.setRemoteDescription(a.localDescription);
		await b.setLocalDescription(await b.createAnswer()); await full(b);
		await a.setRemoteDescription(b.localDescription);
		out.a = cands(a).length > 0; out.b = cands(b).length > 0;
		out.named = [...cands(a), ...cands(b)].every((c) => / [0-9a-f-]{36}\.local \d+ typ host/.test(c));
	})().catch((e) => out.failed = String(e));
	</script>`, Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.Tick()
		if got, _ := p.EvalV8(t.Context(), "'stats' in out"); got == "true" {
			break
		}
	}
	const want = `{"a":true,"b":true,"named":true,"got":"hello","stats":0,"track":"audio1"}`
	if got, err := p.EvalV8(t.Context(), "JSON.stringify({ a: out.a, b: out.b, named: out.named, got: out.got, stats: out.stats, track: out.track, failed: out.failed })"); err != nil || got != want {
		t.Errorf("%s %v, want %s", got, err, want)
	}
}
