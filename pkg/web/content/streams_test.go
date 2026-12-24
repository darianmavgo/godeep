package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// scriptCase is an async function in a page, and what it gives as a string.
type scriptCase struct{ name, js, want string }

// streamCases are async functions of Streams, Fetch and XHR and what they
// give in Chromium, as a string.
var streamCases = []scriptCase{
	{"pipeThrough", `async()=>(await all(R().body.pipeThrough(new TextDecoderStream()))).join("|")`, `héllo {"a":1}`},
	{"split character", `async () => (await all(new ReadableStream({ start(c) { c.enqueue(new Uint8Array([0xc3])); c.enqueue(new Uint8Array([0xa9, 65])); c.close() } }).pipeThrough(new TextDecoderStream()))).join("|")`, `éA`},
	{"tee", `async()=>{const[a,b]=R().body.tee();return (await new Response(a).text())+(await new Response(b).text()).length}`, `héllo {"a":1}13`},
	{"Response(stream)", `async()=>new Response(R().body).text()`, `héllo {"a":1}`},
	{"Response(bytes)", `async()=>new Response(new Uint8Array([104,105])).text()`, `hi`},
	{"Request.text", `async()=>new Request("/x",{method:"POST",body:"hi"}).text()`, `hi`},
	{"Request type", `async()=>new Request("/x",{method:"POST",body:new URLSearchParams("a=1")}).headers.get("Content-Type")`, `application/x-www-form-urlencoded;charset=UTF-8`},
	{"clone", `async()=>{const r=R();const c=r.clone();return await r.text()+await c.text()}`, `héllo {"a":1}héllo {"a":1}`},
	{"clone after body", `async()=>{const r=R();r.body;const c=r.clone();return await r.text()+await c.text()}`, `héllo {"a":1}héllo {"a":1}`},
	{"late", `async()=>all(new ReadableStream({async start(c){c.enqueue(1);await new Promise(r=>setTimeout(r,20));c.enqueue(2);c.close()}}))`, `1,2`},
	{"pull", `async()=>{let i=0;return all(new ReadableStream({pull(c){if(i++<3)c.enqueue(i);else c.close()}}))}`, `1,2,3`},
	{"async pull", `async()=>{let i=0;return all(new ReadableStream({async pull(c){await 0;if(i++<3)c.enqueue(i);else c.close()}}))}`, `1,2,3`},
	{"cancel", `async()=>{let why;const s=new ReadableStream({cancel(r){why=r}});await s.cancel("bye");return why}`, `bye`},
	{"break", `async()=>{let c=0;const s=new ReadableStream({pull(k){k.enqueue(1)},cancel(){c=1}});for await(const x of s)break;return c+","+s.locked}`, `1,false`},
	{"transform", `async()=>all(new ReadableStream({start(c){for(const x of [1,2,3])c.enqueue(x);c.close()}}).pipeThrough(new TransformStream({transform(x,c){if(x!=2)c.enqueue(x*10)},flush(c){c.enqueue("end")}})))`, `10,30,end`},
	{"pipeTo", `async()=>{const got=[];await new ReadableStream({start(c){for(const x of "abc")c.enqueue(x);c.close()}}).pipeTo(new WritableStream({async write(x){await 0;got.push(x)},close(){got.push("closed")}}));return got}`, `a,b,c,closed`},
	{"what Chromium lacks", `async()=>["from" in ReadableStream,await new TransformStream({cancel(){throw 1}}).readable.cancel()]`, `false,`},
	{"byob request", `async()=>{const s=new ReadableStream({type:"bytes",pull(c){const v=c.byobRequest.view;v[0]=7;v[1]=8;c.byobRequest.respond(2)}});const r=s.getReader({mode:"byob"});const a=await r.read(new Uint16Array(3));const b=await r.read(new Uint8Array(6),{min:5});return [a.value.length,a.value[0],b.value.length,[...b.value]]}`, `1,2055,6,7,8,7,8,7,8`},
	{"byte tee", `async()=>{const [a,b]=new ReadableStream({type:"bytes",start(c){c.enqueue(new Uint8Array([1,2]));c.close()}}).tee();const x=await a.getReader({mode:"byob"}).read(new Uint8Array(1)),y=await b.getReader().read();return [x.value[0],[...y.value]]}`, `1,1`},
	{"patched promises", `async()=>{const t=Promise.prototype.then;let n=0,i=0;const await0=()=>{};Promise.prototype.then=function(...a){n++;return t.apply(this,a)};try{await0(new ReadableStream({pull(c){if(i++<3)c.enqueue(i);else c.close()}}).pipeTo(new WritableStream()))}finally{Promise.prototype.then=t}return n}`, `0`},
	{"unzip in chunks", `async()=>{const z=await new Response(new Blob(["héllo"]).stream().pipeThrough(new CompressionStream("deflate"))).bytes();const d=new DecompressionStream("deflate"),w=d.writable.getWriter(),r=d.readable.getReader();for(const x of z)w.write(new Uint8Array([x])).catch(()=>{});const got=new TextDecoder().decode((await r.read()).value);w.write(new Uint8Array(1)).catch(()=>{});try{await r.read()}catch(e){return got+","+e.message}}`, `héllo,Junk found after end of compressed data.`},
	{"zip cut short", `async()=>{const d=new DecompressionStream("gzip"),w=d.writable.getWriter();w.write(new Uint8Array([31,139,8])).catch(()=>{});w.close().catch(()=>{});try{await new Response(d.readable).bytes()}catch(e){return e.name+e.message}}`, `TypeErrorCompressed input was truncated.`},
	{"headers", `async()=>{const h=new Headers([["B","2"],["a"," 1 "],["set-cookie","x"],["Set-Cookie","y"]]);h.append("a","3");const it=h.keys(),first=it.next().value;h.delete("b");return [[...h].join(";"),h.getSetCookie().length,first,it.next().value]}`, `a,1, 3;set-cookie,x;set-cookie,y,2,a,set-cookie`},
	{"header guards", `async()=>{const why=f=>{try{f()}catch(e){return e.message}},q=new Request("/x",{headers:{cookie:"a",DNT:"1",ok:"2","x-http-method":"GET, trace"}}),n=new Request("/x",{mode:"no-cors",headers:{accept:"a/b","x-y":"1","content-type":"application/json"}});return [[...q.headers].join(),[...n.headers].join(),why(()=>Response.error().headers.append("a","b")),why(()=>new Headers({"a b":"c"})),why(()=>new Headers({a:"\u0100"}))].join("|")}`, `ok,2|accept,a/b|Failed to execute 'append' on 'Headers': Headers are immutable|Failed to construct 'Headers': Invalid name|Failed to construct 'Headers': String contains non ISO-8859-1 code point.`},
	{"bad requests", `async()=>{const why=(...a)=>{try{new Request(...a);return "fine"}catch(e){return e.message.replace("Failed to construct 'Request': ","")}};const body=new ReadableStream();return [why("http://a:b@c/"),why("/x",{method:"TRACE"}),why("/x",{mode:"navigate"}),why("/x",{cache:"only-if-cached"}),why("/x",{method:"POST",body}),why("/x",{method:"PUT",mode:"no-cors"}),why("/x",{priority:"urgent"})].join("|")}`, `Request cannot be constructed from a URL that includes credentials: http://a:b@c/|'TRACE' HTTP method is unsupported.|Cannot construct a Request with a RequestInit whose mode member is set as 'navigate'.|'only-if-cached' can be set only with 'same-origin' mode|The ` + "`duplex`" + ` member must be specified for a request with a streaming body|'PUT' is unsupported in no-cors mode.|Failed to read the 'priority' property from 'RequestInit': The provided value 'urgent' is not a valid enum value of type FetchPriority.`},
	{"request of a request", `async()=>{const a=new Request("/x",{method:"POST",body:"hi",headers:{a:"1"}}),b=new Request(a),c=new AbortController(),d=new Request(b.clone(),{signal:c.signal});c.abort();return [a.bodyUsed,b.bodyUsed,await b.text(),b.headers.get("a"),d.signal.aborted,d.signal!==c.signal,b.signal.aborted]}`, `true,false,hi,1,true,true,false`},
	{"read twice", `async()=>{const r=new Response("a");await r.text();try{await r.json()}catch(e){return [e.message,r.body.locked]}}`, `Failed to execute 'json' on 'Response': body stream already read,true`},
	{"thenable objects", `async()=>{Object.defineProperty(Object.prototype,"then",{configurable:true,get(){return undefined},set(){}});let n=0;Object.defineProperty(Object.prototype,"then",{configurable:true,get(){if("done" in this||"bytes" in this||"text" in this)n++}});try{const t=await new Response(new ReadableStream({start(c){c.enqueue(new Uint8Array([104,105]));c.close()}})).text();return [t,n]}finally{delete Object.prototype.then}}`, `hi,0`},
	{"textStream", `async()=>(await all(new Response("a\u00e9").textStream())).join("")`, `aé`},
	{"cut form", `async()=>{const h={"Content-Type":"multipart/form-data; boundary=b"};try{await new Response("--b\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\n1\r\n",{headers:h}).formData()}catch(e){return e.name}}`, `TypeError`},
	{"pipeTo sink error", `async()=>{let c;const s=new ReadableStream({pull(k){k.enqueue(1)},cancel(e){c=e}});try{await s.pipeTo(new WritableStream({write(){throw new Error("full")}}))}catch(e){return e.message+","+(c&&c.message)}}`, `full,full`},
	{"pipeTo abort", `async()=>{const a=new AbortController();setTimeout(()=>a.abort(),10);try{await new ReadableStream({}).pipeTo(new WritableStream(),{signal:a.signal})}catch(e){return e.name}}`, `AbortError`},
	{"writer", `async()=>{const log=[];const w=new WritableStream({write(x){log.push(x)}}).getWriter();const d=w.desiredSize;w.write(1);const e=w.desiredSize;await w.ready;w.write(2);await w.close();return [d,e,...log]}`, `1,0,1,2`},
	{"gzip", `async()=>{const z=await new Response(R().body.pipeThrough(new CompressionStream("gzip"))).bytes();return [z[0],z[1],await new Response(new Blob([z]).stream().pipeThrough(new DecompressionStream("gzip"))).text()]}`, `31,139,héllo {"a":1}`},
	{"byob", `async()=>{const r=R().body.getReader({mode:"byob"});const a=await r.read(new Uint8Array(4));const b=await r.read(new Uint8Array(100));const c=await r.read(new Uint8Array(1));return [a.value.length,b.value.length,c.done]}`, `4,10,true`},
	{"no devices", `async()=>{const m=navigator.mediaDevices,n=async c=>{try{await m.getUserMedia(c)}catch(e){return e.name}};return [(await m.enumerateDevices()).length,await n({audio:true}),await n({video:{width:640}}),await n({}),(await navigator.permissions.query({name:"camera"})).state,(await navigator.permissions.query({name:"microphone"})).state]}`, `0,NotAllowedError,NotAllowedError,TypeError,denied,denied`},
	{"json", `async()=>(await Response.json({a:[1]}).json()).a`, `1`},
	{"headers", `async()=>[...new Headers([["B"," 2 "],["a","1"],["b","3"]])].join(";")`, `a,1;b,2, 3`},
	{"formData", `async()=>{const f=new FormData;f.append("é","ü");f.append("f",new File(["x\r\ny"],"n.txt",{type:"text/css"}));const g=await new Response(f).formData();const u=g.get("f");return [g.get("é"),u.name,u.type,await u.text()]}`, "ü,n.txt,text/css,x\r\ny"},
	{"fetch data", `async()=>(await fetch("data:text/plain,h%C3%A9 i")).text()`, `hé i`},
	{"fetch data b64", `async()=>{const r=await fetch("data:text/plain;base64,aGk=");return [r.headers.get("content-type"),await r.text()]}`, `text/plain,hi`},
	{"blob url", `async()=>(await fetch(URL.createObjectURL(new Blob(["bb"])))).text()`, `bb`},
	{"xhr", `()=>new Promise(r=>{const x=new XMLHttpRequest;const s=[];for(const e of ["loadstart","load","loadend","progress"])x.addEventListener(e,()=>s.push(e));x.onreadystatechange=()=>s.push(x.readyState);x.addEventListener("loadend",()=>r(s.join()+" "+x.status+x.responseText));x.open("GET","data:text/plain,hi");x.send()})`, `1,loadstart,2,3,progress,4,load,loadend 200hi`},
	{"tags", `async()=>[R(),new Headers,R().body].join()`, `[object Response],[object Headers],[object ReadableStream]`},
	{"read twice", `async () => { const r = R(); await r.text(); try { await r.text() } catch (e) { return [r.bodyUsed, e.name] } }`, `true,TypeError`},
	{"source error", `async () => { try { await all(new ReadableStream({ start(c) { c.enqueue(1); setTimeout(() => c.error(new Error("boom")), 5) } })) } catch (e) { return e.message } }`, `boom`},
	{"bad gzip", `async () => { try { await new Response(new Blob(["nope"]).stream().pipeThrough(new DecompressionStream("gzip"))).text() } catch (e) { return e.name } }`, `TypeError`},
	{"GET body", `async () => { try { new Request("/x", { body: "a" }) } catch (e) { return e.name } }`, `TypeError`},

	// From the server below.
	{"empty 404", `async () => { const r = await fetch("/missing"); return [r.ok, r.status, (await r.text()).length] }`, `false,404,0`},
	{"204", `async () => { const r = await fetch("/none"); return [r.status, r.body.locked, r.statusText] }`, `204,false,No Content`},
	{"redirect", `async () => { const r = await fetch("/moved"); return [r.redirected, new URL(r.url).pathname, await r.text()] }`, `true,/echo,GET  `},
	{"post text", `async () => (await fetch("/echo", { method: "POST", body: "hé" })).text()`, `POST text/plain;charset=UTF-8 hé`},
	{"post request", `async () => (await fetch(new Request("/echo", { method: "POST", body: "hi", headers: { "Content-Type": "application/json" } }))).text()`, `POST application/json hi`},
	{"post gzip", `async () => { const z = await new Response(R().body.pipeThrough(new CompressionStream("gzip"))).blob(); const r = await fetch("/echo", { method: "POST", body: z }); return new Response((await r.blob()).slice(6).stream().pipeThrough(new DecompressionStream("gzip"))).text() }`, `héllo {"a":1}`},
	{"abort", `async () => { const a = new AbortController(); setTimeout(() => a.abort(), 20); try { await fetch("/slow", { signal: a.signal }) } catch (e) { return e.name } }`, `AbortError`},
	{"xhr json", `() => new Promise((r) => { const x = new XMLHttpRequest; x.responseType = "json"; x.onload = () => r([x.status, x.response.a, x.getResponseHeader("content-type")]); x.open("GET", "/json"); x.send() })`, `200,1,application/json`},
	{"xhr 404", `() => new Promise((r) => { const x = new XMLHttpRequest; x.onload = () => r("load " + x.status); x.onerror = () => r("error"); x.open("GET", "/missing"); x.send() })`, `load 404`},
	{"xhr timeout", `() => new Promise((r) => { const x = new XMLHttpRequest; x.timeout = 20; x.ontimeout = () => r("timeout " + x.readyState); x.open("GET", "/slow"); x.send() })`, `timeout 4`},
}

func TestStreamsAndFetch(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<!doctype html><script>
			globalThis.all = async (s) => { const r = []; for await (const c of s) r.push(c); return r };
			globalThis.R = () => new Response('héllo {"a":1}');
			</script>`)
		case "/missing":
			w.WriteHeader(404)
		case "/none":
			w.WriteHeader(204)
		case "/moved":
			http.Redirect(w, r, "/echo", http.StatusFound)
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"a":1}`)
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-stop:
			}
		case "/echo":
			io.WriteString(w, r.Method+" "+r.Header.Get("Content-Type")+" ")
			io.Copy(w, r.Body)
		}
	}))
	defer srv.Close()
	defer close(stop)
	runCases(t, srv.URL, streamCases)
}

// runCases runs the cases one after the other in the page at url.
func runCases(t *testing.T, url string, cases []scriptCase) {
	t.Helper()
	p, err := LoadWithOptions(context.Background(), url, Options{Fetcher: fetch.New(), WallClock: true, Settle: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range cases {
		if err := p.Runtime.Eval(`res = undefined; (`+c.js+`)().then((v) => res = "" + v, (e) => res = "rejected: " + e)`, c.name); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got := "nothing after 5 s"
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			p.Tick()
			if v, ok := p.Runtime.V8().GetGlobal("res"); ok && v.ToString() != "undefined" {
				got = v.ToString()
				break
			}
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
