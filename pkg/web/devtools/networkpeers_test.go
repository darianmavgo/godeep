package devtools

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestNetworkPeers has WebRTC reach nobody while the tools have the tab offline or block it,
// as in Chromium's webrtc-offline-by-rule.js, and go on afterwards.
func TestNetworkPeers(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<script>
const gather = async () => {
	const pc = new RTCPeerConnection, all = [];
	pc.createDataChannel("x");
	const end = new Promise((r) => { pc.onicecandidate = (e) => { if (e.candidate) all.push(e.candidate.candidate); else r(); } });
	await pc.setLocalDescription(await pc.createOffer());
	await end;
	pc.close();
	return all.length;
};
let a, b, line, got = "";
const pair = async () => {
	a = new RTCPeerConnection; b = new RTCPeerConnection;
	a.onicecandidate = (e) => b.addIceCandidate(e.candidate); b.onicecandidate = (e) => a.addIceCandidate(e.candidate);
	line = a.createDataChannel("line");
	b.ondatachannel = (e) => { e.channel.onmessage = (m) => { got += m.data } };
	const open = new Promise((r) => { line.onopen = r });
	await a.setLocalDescription(await a.createOffer());
	await b.setRemoteDescription(a.localDescription);
	await b.setLocalDescription(await b.createAnswer());
	await a.setRemoteDescription(b.localDescription);
	await open;
	return "open";
};
const come = async (ms) => { for (const end = Date.now() + ms, had = got; got === had && Date.now() < end;) await new Promise((r) => setTimeout(r, 20)); return "got:" + got };
</script>`))
	}))
	defer s.Close()
	c := newOwn(t, s.URL+"/")
	is := func(when, what, want string) {
		t.Helper()
		l := c.do("Runtime.evaluate", `{"expression":"`+what+`","awaitPromise":true,"returnByValue":true}`)
		for end := time.Now().Add(20 * time.Second); !strings.Contains(strings.Join(l, ""), `"value"`) && time.Now().Before(end); {
			l = append(l, c.run("undefined")...)
		}
		if got := strings.Join(l, "\n"); !strings.Contains(got, `"value":`+want) {
			t.Errorf("%s: %.600s, want %s", when, got, want)
		}
	}
	is("at first", "gather().then((n) => n > 0)", "true")
	is("at first", "pair()", `"open"`)
	is("at first", "line.send('1'), come(9000)", `"got:1"`)
	c.do("Network.emulateNetworkConditionsByRule", `{"matchedNetworkConditions":[],"blockP2P":true}`)
	is("blocked", "gather()", "0")
	is("blocked", "line.send('2'), come(700)", `"got:1"`)
	c.do("Network.emulateNetworkConditionsByRule", `{"matchedNetworkConditions":[],"blockP2P":false}`)
	is("no longer", "come(9000)", `"got:12"`)
	is("no longer", "gather().then((n) => n > 0)", "true")
	c.do("Network.emulateNetworkConditions", `{"offline":true,"latency":0,"downloadThroughput":-1,"uploadThroughput":-1}`)
	is("offline", "gather()", "0")
	c.do("Network.emulateNetworkConditions", `{"offline":false,"latency":0,"downloadThroughput":-1,"uploadThroughput":-1}`)
	is("online", "gather().then((n) => n > 0)", "true")
}
