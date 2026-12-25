package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// What Chromium 162 answers for documents that a script writes into a frame.
func TestWrittenFrames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!DOCTYPE html><body><script>
			const S = "<" + "script>", E = "</" + "script>";
			const F = () => { const f = document.createElement("iframe"); document.body.append(f); return f };
			const at = (d) => d.childNodes.length + d.compatMode.slice(0, 4) + d.readyState + (d.body ? d.body.innerHTML : "-");
		</script>`)
	}))
	defer srv.Close()
	runCases(t, srv.URL, []scriptCase{
		{"steps", `async()=>{const f=F(),d=f.contentDocument,o=[at(d)];d.open();o.push(at(d));d.write(null);o.push(at(d));d.write("<p>a&am");o.push(at(d));d.write("p;b<b");o.push(at(d));d.write(">c</b>");o.push(at(d));d.close();o.push(at(d),d.URL===location.href);return o.join("|")}`,
			`1Backcomplete|0CSS1loading-|1Backloadingnull|1Backloadingnull<p>a</p>|1Backloadingnull<p>a&amp;b</p>|1Backloadingnull<p>a&amp;b<b>c</b></p>|1Backcompletenull<p>a&amp;b<b>c</b></p>|true`},
		{"doctype", `async()=>{const d=F().contentDocument,o=[];d.write("<!doctype html");o.push(at(d));d.write(">");o.push(at(d));d.close();o.push(at(d));d.write("<!doctype html public '-//w3c//dtd html 3.2//en'>");d.close();o.push(at(d),d.doctype.publicId);return o.join("|")}`,
			`0CSS1loading-|1CSS1loading-|2CSS1complete|2Backcomplete|-//w3c//dtd html 3.2//en`},
		{"scripts write in their place", `async()=>{const f=F(),d=f.contentDocument;f.contentWindow.o=[];d.write("<b>1</b>"+S+"document.write('<i>2');o.push(document.body.children.length)"+E+"3</i><u>4</u>"+S+"o.push(document.body.textContent.length>0,document.querySelectorAll('i,u').length);document.close()"+E+"5");return [f.contentWindow.o.join(),d.readyState,d.body.querySelector("i").textContent,d.body.lastChild.data].join("|")}`,
			`3,true,2|complete|23|5`},
		{"events", `async()=>{const f=F(),w=f.contentWindow,d=f.contentDocument,o=w.o=[];f.onload=()=>o.push("frame");d.open();w.addEventListener("load",()=>o.push("load"));d.write("<p>"+S+"document.addEventListener('DOMContentLoaded',()=>o.push(document.readyState))"+E);d.close();o.push("after");return o.join()}`,
			`interactive,load,frame,after`},
		{"opened again", `async()=>{const d=F().contentDocument;d.write("a");d.open();d.write("b");d.close();return at(d)}`, `1Backcompleteb`},
		{"other documents", `async()=>{const d=document.implementation.createHTMLDocument("t");d.write("<title>u</title>x");d.close();const x=new DOMParser().parseFromString("<a/>","text/xml");let e;try{x.write("")}catch(r){e=r.name}return [d.title,d.body.innerHTML,e,x.compatMode].join()}`, `u,x,InvalidStateError,CSS1Compat`},
	})
}
