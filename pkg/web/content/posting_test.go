package content

import (
	"strings"
	"testing"
)

// The target of a window's postMessage is an address: what counts is its
// origin, however it is written. The answers are Chromium 162's.
func TestMessageTargets(t *testing.T) {
	const in = `<body><script>
	const id = location.search.slice(1), T = "http://" + location.host.replace("localhost", "127.0.0.1");
	addEventListener("message", (e) => e.ports[0].postMessage(e.data));
	for (const [k, t] of Object.entries({ all: "*", own: "/", origin: T, slash: T + "/", path: T + "/a?b", port: "http://127.0.0.1:80", none: undefined, bad: "bad", empty: "" })) {
		const c = new MessageChannel();
		c.port1.onmessage = (e) => parent.postMessage([id, k, "answered", e.data], "*");
		try { parent.postMessage([id, k, "sent"], t, [c.port2]); } catch (e) { parent.postMessage([id, k, e.name], "*"); }
	}
	</script>`
	p := framed(t, map[string]string{"/in": in, "/": `<body><script>
	const said = [], frames_ = [];
	addEventListener("message", (e) => {
		said.push(e.data.slice(0, 3).join(" ") + (e.source === frames_[e.data[0]].contentWindow ? "" : " by another"));
		if (e.ports[0]) e.ports[0].postMessage(1);
	});
	for (const [id, host] of [["near", location.host], ["far", location.host.replace("127.0.0.1", "localhost")]]) {
		const f = frames_[id] = document.createElement("iframe");
		f.src = "http://" + host + "/in?" + id;
		document.body.append(f);
		f.onload = () => { for (const [k, t] of Object.entries({ all: "*", own: "/", origin: "http://" + host, path: "http://" + host.toUpperCase() + "/x", bad: "bad" })) {
			const c = new MessageChannel();
			c.port1.onmessage = () => said.push(id + " got " + k);
			try { f.contentWindow.postMessage(1, t, [c.port2]); } catch (e) { said.push(id + " " + k + " " + e.name); }
		} };
	}
	</script>`}, nil)
	want := `far all answered
far all sent
far bad SyntaxError
far bad SyntaxError
far empty SyntaxError
far got all
far got origin
far got path
far origin answered
far origin sent
far path answered
far path sent
far slash answered
far slash sent
near all answered
near all sent
near bad SyntaxError
near bad SyntaxError
near empty SyntaxError
near got all
near got origin
near got own
near got path
near none answered
near none sent
near origin answered
near origin sent
near own answered
near own sent
near path answered
near path sent
near slash answered
near slash sent`
	got := ""
	until(t, p, "all messages", func() bool {
		got, _ = p.EvalV8(t.Context(), `said.sort().join("\n")`)
		return strings.Count(got, "\n") >= strings.Count(want, "\n")
	})
	if got != want {
		t.Errorf("got\n%s", got)
	}
}
