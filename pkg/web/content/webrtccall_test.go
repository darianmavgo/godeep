package content

import (
	"context"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// Two connections of one page make a call: what each offers and hears of the
// other, in which order, as in Chromium 162.
func TestWebRTCCall(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://page.example/", `<!doctype html><body><script>
	const log = [], ways = (pc) => pc.getTransceivers().map((t) => [t.mid, t.direction, t.currentDirection].join("/")).join();
	let state = "", cands = 0, out = {};
	const a = new RTCPeerConnection(), b = new RTCPeerConnection();
	a.onicecandidate = (e) => { if (e.candidate) { cands++; b.addIceCandidate(e.candidate); } };
	b.onicecandidate = (e) => { if (e.candidate) { cands++; a.addIceCandidate(e.candidate); } };
	a.onconnectionstatechange = () => state = a.connectionState;
	a.onsignalingstatechange = () => log.push("a " + a.signalingState);
	b.onsignalingstatechange = () => log.push("b " + b.signalingState);
	b.ontrack = (e) => log.push(["b track", e.track.kind, e.streams.length, e.receiver.track === e.track, e.transceiver.mid].join(" "));
	a.ontrack = (e) => log.push("a track " + e.track.kind);
	a.onnegotiationneeded = async () => {
		log.push("needed");
		await a.setLocalDescription();
		out.lines = a.localDescription.sdp.split("\r\n").filter((l) => /^m=/.test(l)).map((l) => l.split(" ")[0]).join();
		out.offered = ways(a);
		await b.setRemoteDescription(a.localDescription);
		await b.setLocalDescription();
		await a.setRemoteDescription(b.localDescription);
		out.a = ways(a); out.b = ways(b);
		const s = b.addTrack(a.getReceivers()[0].track);
		out.added = [ways(b), b.getSenders().indexOf(s)].join();
		b.removeTrack(s); out.removed = ways(b); out.done = true;
	};
	const audio = a.addTransceiver("audio");
	const video = a.addTransceiver("video", { direction: "recvonly" });
	out.first = [audio.mid, audio.direction, audio.currentDirection, audio.sender.track, audio.receiver.track.kind, a.getSenders().length, audio instanceof RTCRtpTransceiver].join();
	try { a.addTransceiver("text"); } catch (e) { out.kind = e.name; }
	try { new RTCRtpSender(); } catch (e) { out.made = e.name; }
	</script>`, Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.Tick()
		if got, _ := p.EvalV8(t.Context(), "state + !!out.done"); got == "connectedtrue" {
			break
		}
	}
	for _, c := range [][2]string{
		{"state", "connected"}, {"cands > 1", "true"},
		{"out.first", ",sendrecv,,,audio,2,true"}, {"out.kind", "TypeError"}, {"out.made", "TypeError"},
		{"out.lines", "m=audio,m=video"}, {"out.offered", "0/sendrecv/,1/recvonly/"},
		{"out.a", "0/sendrecv/sendonly,1/recvonly/inactive"}, {"out.b", "0/recvonly/recvonly,1/inactive/inactive"},
		{"out.added", "0/sendrecv/recvonly,1/inactive/inactive,0"}, {"out.removed", "0/recvonly/recvonly,1/inactive/inactive"},
		{"log.join()", "needed,a have-local-offer,b have-remote-offer,b track audio 0 true 0,b stable,a stable"},
	} {
		if got, err := p.EvalV8(t.Context(), "String("+c[0]+")"); err != nil || got != c[1] {
			t.Errorf("%s: %q %v, want %q", c[0], got, err, c[1])
		}
	}
}
