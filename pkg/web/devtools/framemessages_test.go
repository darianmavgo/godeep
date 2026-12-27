package devtools

import "testing"

// TestFrameMessages: what frames log before the tools are open names the frame's own
// files and scripts; a frame made from text is about:srcdoc.
func TestFrameMessages(t *testing.T) {
	like(t, "framemessages", map[string]string{
		"/": `<!doctype html><title>Top</title><link rel=icon href=data:,><script src=/site.js></script>
<iframe id=two srcdoc="<b>Text</b><script>console.log('in srcdoc'); import('./m.mjs').then(() => setTimeout(() => { late.y }))</script>"></iframe>`,
		"/site.js": "console.log('top')",
		"/m.mjs":   "console.log('a module')",
	}, "Runtime.enable {}", "Log.enable {}", `Runtime.evaluate {"expression": "console.log(\"again\")"}`)
	like(t, "framemessages2", map[string]string{
		"/": `<!doctype html><title>Top</title><link rel=icon href=data:,><script>console.log('top')</script>
<iframe id=one src=/in></iframe>`,
		"/in":   "<!doctype html><title>Inside</title><script>console.log('inside');\nonload = () => { console.warn('later'); late.x }</script><iframe src=/deep></iframe>",
		"/deep": "<p>Deep<script>function f() { console.error('deep') }\nf()</script>",
	}, "Runtime.enable {}", "Log.enable {}", `Runtime.evaluate {"expression": "console.log(\"again\")"}`)
}
