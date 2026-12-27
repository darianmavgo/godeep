package devtools

import "testing"

// TestBoxedFrame: a sandboxed frame is a target of its own, and the page around it has
// neither its files nor its messages.
func TestBoxedFrame(t *testing.T) {
	like(t, "boxed", map[string]string{
		"/": `<!doctype html><title>Top</title><link rel=icon href=data:,><p>Text<iframe sandbox=allow-scripts src=/boxed></iframe><iframe sandbox="allow-scripts allow-same-origin" src=/open></iframe>
<iframe allow=fullscreen allowfullscreen src=/plain></iframe>`,
		"/boxed": `<!doctype html><title>Boxed</title><p>Boxed<script>console.log("boxed"); fetch("/data").catch(() => 0)</script><img src=/none.png>`,
		"/open":  `<!doctype html><title>Open</title><p>Open`,
		"/plain": "<p>Plain",
		"/data":  "1",
	}, "Log.enable {}", "Page.enable {}", "Page.getFrameTree {}", "Page.getResourceTree {}")
}
