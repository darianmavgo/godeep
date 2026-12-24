package content

import "testing"

// Streams go to a worker and come back, with their chunks, end and errors. The
// second chunk of down is read as its source fails, and pipeTo, which carries
// it over, then leaves it out, as Chromium's pipe_to_engine.cc does.
func TestStreamsSent(t *testing.T) {
	p := framed(t, map[string]string{
		"/": `<p id=out></p><script id=work type="text/plain">
const up = new TransformStream({ transform(x, c) { c.enqueue([x]); } });
let n = 0;
const down = new ReadableStream({ pull(c) { if (n++ < 2) c.enqueue(n); else c.error(new RangeError("no more")); } });
postMessage([up, down], [up, down]);
</script><script>
const w = new Worker(URL.createObjectURL(new Blob([document.getElementById("work").textContent]))), said = [];
w.onmessage = async (e) => {
	const [up, down] = e.data, writer = up.writable.getWriter();
	said.push(e.ports.length);
	(async () => { await writer.write({ n: 1 }); await writer.write("two"); await writer.close(); })();
	for await (const x of up.readable) said.push(x);
	try { for await (const x of down) said.push(x); } catch (e) { said.push(e.name, e.message); }
	try { structuredClone(down); } catch (e) { said.push(e.message); }
	down.getReader();
	try { structuredClone(down, { transfer: [down] }); } catch (e) { said.push(e.message); }
	document.getElementById("out").textContent = JSON.stringify(said);
};
</script>`,
	}, nil)
	const want = `[0,[{"n":1}],["two"],1,"RangeError","no more","Failed to execute 'structuredClone' on 'Window': A ReadableStream could not be cloned because it was not transferred.","Failed to execute 'structuredClone' on 'Window': Cannot transfer a locked stream"]`
	until(t, p, "the streams have said it all", func() bool { return p.Doc.ByID("out").TextContent() != "" })
	if got := p.Doc.ByID("out").TextContent(); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
