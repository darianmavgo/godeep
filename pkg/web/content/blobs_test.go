package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// What a script makes a blob: address for loads wherever an address does, as
// in Chrome.
func TestBlobAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><div id=q></div><script>
const U = (s, t) => URL.createObjectURL(new Blob([s], { type: t }));
const add = (tag, o, f) => new Promise((r) => {
	const e = document.createElement(tag);
	e.onload = () => r("load " + f(e));
	e.onerror = () => r("error");
	Object.assign(e, o);
	document.head.append(e);
});
const show = async (r) => [r.status, r.statusText, r.type, JSON.stringify([...r.headers]), await r.text()].join(" ");
</script>`)
	}))
	defer srv.Close()
	runCases(t, srv.URL, []scriptCase{
		{"fetch", `async () => show(await fetch(U("hello", "text/plain") + "#x"))`, `200 OK basic [["content-length","5"],["content-type","text/plain"]] hello`},
		{"a part", `async () => show(await fetch(U("hello", ""), { headers: { Range: "bytes=1-2" } }))`, `206 OK basic [["content-length","2"],["content-range","bytes 1-2/5"],["content-type",""]] el`},
		{"POST", `() => fetch(U("hello", ""), { method: "POST" })`, "rejected: TypeError: Failed to fetch"},
		{"revoked", `() => { const u = U("a", ""); URL.revokeObjectURL(u); return fetch(u); }`, "rejected: TypeError: Failed to fetch"},
		{"revoked after the request was made", `async () => { const u = U("a", ""), r = new Request(u); URL.revokeObjectURL(u); return (await fetch(r.clone())).text(); }`, "a"},
		{"script", `() => add("script", { src: U("window.x = 1", "text/javascript") }, () => window.x)`, "load 1"},
		{"module", `() => add("script", { type: "module", src: U("window.y = 2", "text/javascript") }, () => window.y)`, "load 2"},
		{"import()", `async () => (await import(U("export default 3", "text/javascript"))).default`, "3"},
		{"style sheet", `() => add("link", { rel: "stylesheet", href: U("#q { width: 33px }", "text/css") }, () => getComputedStyle(document.getElementById("q")).width)`, "load 33px"},
		{"picture", `() => add("img", { src: U('<svg xmlns="http://www.w3.org/2000/svg" width="12" height="9"/>', "image/svg+xml") }, (e) => e.naturalWidth)`, "load 12"},
		{"in a worker", `() => new Promise((r) => {
	const w = new Worker(U("onmessage = (e) => { importScripts(e.data[0]); fetch(e.data[1]).then((a) => a.text()).then((t) => postMessage([z, t, URL.createObjectURL(new Blob(['back']))])); }", ""));
	w.onmessage = async (e) => r(e.data[0] + e.data[1] + await (await fetch(e.data[2])).text());
	w.onerror = (e) => r(e.message);
	w.postMessage([U("self.z = 5", ""), U("hello", "")]);
})`, "5helloback"},
		{"revoked picture", `() => { const u = U("<svg/>", "image/svg+xml"); URL.revokeObjectURL(u); return add("img", { src: u }, () => ""); }`, "error"},
		{"frame", `() => add("iframe", { src: U("<p>in</p><script>parent.z = location.protocol + (origin === parent.origin)<\/script>", "text/html") }, (e) => e.contentDocument.body.firstChild.textContent + window.z)`, "load inblob:true"},
	})
}
