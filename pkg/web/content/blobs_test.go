package content

import (
	"strings"
	"testing"
)

// answers runs an async function body in a page and returns the strings it gives.
func answers(t *testing.T, body string) []string {
	t.Helper()
	p := framed(t, map[string]string{"/": `<script>(async () => {` + body + `})().then((a) => { window.got = a; }, (e) => { window.got = ["failed: " + e]; });</script>`}, nil)
	until(t, p, "the answers", func() bool { return eval(t, p, "String(!!window.got)") == "true" })
	return strings.Split(eval(t, p, "got.join('~')"), "~")
}

func sameAnswers(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %q, not %q", i, got[i], want[i])
		}
	}
}

func TestFileReader(t *testing.T) {
	got := answers(t, `
		const read = (how, blob, ...more) => new Promise((f) => { const r = new FileReader(); r.onload = () => f(r.result); r[how](blob, ...more); });
		const log = [];
		const r = new FileReader();
		for (const type of ["loadstart", "progress", "load", "loadend"]) r.addEventListener(type, (e) => log.push(type + r.readyState + (r.result === null ? "-" : "+") + e.loaded + "/" + e.total));
		r.readAsText(new Blob(["TEST"]));
		log.push("asked" + r.readyState);
		const out = {};
		try { r.readAsText(new Blob([])); } catch (e) { out.Busy = e.name; }
		await new Promise((f) => r.addEventListener("loadend", f));
		out.Events = log.join(" ");
		out.Text = r.result;
		out.UTF16 = await read("readAsText", new Blob(["TEST"]), "UTF-16");
		out.URL = await read("readAsDataURL", new Blob(["a"], { type: "Text/Plain" }));
		out.Binary = await read("readAsBinaryString", new Blob([new Uint8Array([0, 255])]));
		const a = new FileReader(), seen = [];
		a.onabort = () => seen.push("abort" + a.readyState); a.onloadend = () => seen.push("end"); a.onload = () => seen.push("load");
		a.readAsArrayBuffer(new Blob(["x"])); a.abort(); a.abort();
		await new Promise((f) => setTimeout(f, 30));
		out.Abort = seen.join(" ") + " " + a.error.name + " " + a.result;
		out.Handler = String(FileReader.DONE) + a.LOADING + ("onload" in FileReader.prototype);
		return [out.Events, out.Text, out.UTF16, out.URL, out.Binary.length + "," + out.Binary.charCodeAt(1), out.Abort, out.Busy, out.Handler];`)
	sameAnswers(t, got, []string{"asked1 loadstart1-0/4 progress1-4/4 load2+4/4 loadend2+4/4", "TEST", "\u4554\u5453", "data:text/plain;base64,YQ==", "2,255", "abort2 end AbortError null", "InvalidStateError", "21true"})
}

func TestBlobParts(t *testing.T) {
	got := answers(t, `
		const out = [];
		const text = async (...a) => out.push(await new Blob(...a).text());
		const fails = (f) => { try { f(); out.push("nothing thrown"); } catch (e) { out.push(e.name); } };
		await text(new Uint8Array([1, 2, 3]));
		await text(["a", new Blob(["b"]), 3, null]);
		await text(["1\\r\\n2\\r3\\n4"].map((s) => s)); out[out.length - 1] = JSON.stringify(out.at(-1));
		fails(() => new Blob("text")); fails(() => new Blob(null)); fails(() => new Blob({})); fails(() => new Blob([], 1)); fails(() => new Blob([], { endings: "x" })); fails(() => new File([]));
		const b = new Blob(["0123456789"], { type: "TEXT/x\u00ff" });
		out.push(b.type + "|" + b.slice(0, 1, "A/B").type, await b.slice(-3).text(), await b.slice(2, -5).text(), await b.slice(5, 2).text(), await b.slice(3, undefined).text());
		const f = new File(["x"], "a/b", { lastModified: 5.9, type: "q" });
		out.push([f.name, f.lastModified, f.type, f.size, f.webkitRelativePath].join());
		b.type = "changed"; out.push(b.type);
		return out;`)
	want := []string{"123", "ab3null", `"1\\r\\n2\\r3\\n4"`, "TypeError", "TypeError", "TypeError", "TypeError", "TypeError", "TypeError", "|a/b", "789", "234", "", "3456789", "a/b,5,q,1,", ""}
	sameAnswers(t, got, want)
}
