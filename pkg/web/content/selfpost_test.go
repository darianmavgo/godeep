package content

import (
	"context"
	"testing"
)

// The answers are Chrome's: an object as the second argument is the options,
// even an array of ports, which then has no transfer.
func TestPostMessageToItself(t *testing.T) {
	p := loadHTML(t, `<script>
		var out = [], got = [];
		addEventListener("message", (e) => got.push(e.data + ":" + e.ports.length));
		var port = () => new MessageChannel().port1;
		var post = (n, ...a) => { try { postMessage(n, ...a); out.push(n + " ok"); } catch (e) { out.push(n + " " + e.name); } };
		post("a", [port()]); post("b", { transfer: [port()] }); post("c", "*", [port()]); post("d", null); post("e", 5); post("f", () => 1); post("g", "");
	</script>`)
	defer p.Close()
	if _, err := p.EvalV8(context.Background(), `new Promise((r) => setTimeout(r, 50))`); err != nil {
		t.Fatal(err)
	}
	evals(t, p, [][2]string{
		{`out.join()`, "a ok,b ok,c ok,d ok,e SyntaxError,f ok,g SyntaxError"},
		{`got.join()`, "a:0,b:1,c:1,d:0,f:0"},
	})
}
