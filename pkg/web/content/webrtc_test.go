package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

func TestGM8JSWebRTCPeerConnectionAndDataChannel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
			<div id="out">pending</div>
			<script>
				const pc1 = new RTCPeerConnection({});
				const pc2 = new RTCPeerConnection({});
				const log = [];
				pc1.onicecandidate = (e) => { if (e.candidate) pc2.addIceCandidate(e.candidate); };
				pc2.onicecandidate = (e) => { if (e.candidate) pc1.addIceCandidate(e.candidate); };
				pc2.ondatachannel = (e) => {
					const ch = e.channel;
					ch.onmessage = (m) => {
						log.push("rx:" + ch.label + ":" + m.data);
						ch.send("ack:" + m.data);
					};
				};
				const dc = pc1.createDataChannel("meet-chat");
				dc.onopen = () => {
					log.push("open:" + pc1.connectionState);
					dc.send("hello-meet-rtc");
				};
				dc.onmessage = (m) => {
					log.push("reply:" + m.data);
					document.getElementById("out").textContent = log.join("|");
				};
				pc1.createOffer()
					.then((offer) => pc1.setLocalDescription(offer).then(() => pc2.setRemoteDescription(offer)))
					.then(() => pc2.createAnswer())
					.then((answer) => pc2.setLocalDescription(answer).then(() => pc1.setRemoteDescription(answer)));
			</script>
		</body></html>`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	p, err := LoadWithOptions(ctx, srv.URL+"/", Options{
		Fetcher:   fetch.New(),
		WallClock: true,
	})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	defer p.Close()

	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case fn := <-p.Runtime.Posted():
			p.Runtime.RunPosted(fn)
		case <-time.After(15 * time.Millisecond):
			p.Runtime.Tick(false)
		}
		if got := p.Doc.ByID("out").TextContent(); got != "pending" {
			// Ensure both sides exchanged real SCTP DataChannel messages over Pion.
			wantSuffix := "|rx:meet-chat:hello-meet-rtc|reply:ack:hello-meet-rtc"
			if len(got) < len(wantSuffix) || got[len(got)-len(wantSuffix):] != wantSuffix {
				t.Fatalf("out = %q, want suffix %q", got, wantSuffix)
			}
			return
		}
	}
	t.Fatalf("timed out waiting for JS WebRTC handshake; out=%q jsErrs=%v", p.Doc.ByID("out").TextContent(), p.JSErrors)
}
