package devtools

import "testing"

// Each frame has an execution context of its own, and its nodes are objects of that one.
func TestFrameContexts(t *testing.T) {
	like(t, "framecontexts", map[string]string{
		"/": `<!DOCTYPE html><title>top</title><body><p id=p>top</p><iframe id=f src=/in name=one></iframe><script>var here = "top"</script>`,
		"/in": `<!DOCTYPE html><title>in</title><body><b id=b onclick="1">in</b><script>var here = "in"
function say() { setTimeout(() => { console.log("from the frame", 1) }, 0) }
function fail() { setTimeout(() => { throw new Error("late") }, 0) }</script>`,
		"/2": `<!DOCTYPE html><title>two</title><body><i id=i>two</i><script>var here = "two"</script>`,
	},
		`Runtime.enable`,
		`Runtime.evaluate {"expression": "here"}`,
		`Runtime.evaluate {"expression": "here", "contextId": 2}`,
		`Runtime.evaluate {"expression": "here", "contextId": 3}`,
		`Runtime.evaluate {"expression": "f.contentWindow"}`,
		`Runtime.evaluate {"expression": "f.contentDocument.body.firstChild"}`,
		`Runtime.evaluate {"expression": "[f.contentWindow.Array(1, 2), f.contentWindow.eval('(function a(b) {})'), f.contentWindow.eval('({a: 1})'), f.contentWindow.eval('new Map([[1, 2]])')]", "generatePreview": true}`,
		`run f.contentWindow.say(); 0`,
		`run f.contentWindow.fail(); 0`,
		`run f.src = "/2"; 0`,
		`Runtime.evaluate {"expression": "f.contentWindow.here"}`,
		`run document.body.append(document.createElement("iframe")); 0`,
		`run f.remove(); 0`,
		`Runtime.disable`,
		`Runtime.enable`,
	)
}

// What the panels do with an element in a frame: $0, its object, its listeners, and worlds of
// the tools' own there.
func TestFrameObjects(t *testing.T) {
	like(t, "frameobjects", map[string]string{
		"/":   `<!DOCTYPE html><title>top</title><body><p id=p>top</p><iframe id=f src=/in></iframe><script>var here = "top"</script>`,
		"/in": `<!DOCTYPE html><title>in</title><body><b id=b onclick="1">in</b><script>var here = "in"; b.addEventListener("keyup", () => {}); b.own = 5</script>`,
	},
		`DOM.enable`,
		`Runtime.enable`,
		`DOM.getDocument {"depth": -1, "pierce": true}`,
		`DOM.setInspectedNode {"nodeId": 18}`,
		`Runtime.evaluate {"expression": "$0", "includeCommandLineAPI": true, "contextId": 2}`,
		`Runtime.evaluate {"expression": "$0.own", "includeCommandLineAPI": true, "contextId": 2}`,
		`Runtime.evaluate {"expression": "$0.own", "includeCommandLineAPI": true}`,
		`Runtime.evaluate {"expression": "$0 === f.contentDocument.getElementById('b')", "includeCommandLineAPI": true}`,
		`DOM.setInspectedNode {"nodeId": 7}`,
		`Runtime.evaluate {"expression": "$0.id + $1.id", "includeCommandLineAPI": true, "contextId": 2}`,
		`Runtime.evaluate {"expression": "$0 === parent.p", "includeCommandLineAPI": true, "contextId": 2}`,
		`DOM.resolveNode {"nodeId": 18}`,
		`DOM.resolveNode {"nodeId": 18, "executionContextId": 2}`,
		`DOM.resolveNode {"nodeId": 18, "executionContextId": 1}`,
		`DOM.resolveNode {"nodeId": 7, "executionContextId": 2}`,
		`LISTENERS f.contentDocument.getElementById("b")`,
		`LISTENERS f.contentWindow`,
		`LISTENERS document {"depth": -1, "pierce": true}`,
		`Runtime.addBinding {"name": "tellMe"}`,
		`Runtime.evaluate {"expression": "tellMe('hi')", "contextId": 2}`,
		`Runtime.globalLexicalScopeNames {"executionContextId": 2}`,
	)
}
