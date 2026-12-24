package content

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// What the browser sends itself is trusted, what scripts send is not, even an
// event of the browser that a script sends again. As in Chrome 159.
func TestTrustedEvents(t *testing.T) {
	const page = `<!doctype html><title>-</title><body><script>(async () => {
const out={};const note=(k,t,ty)=>t.addEventListener(ty,(e)=>{out[k]??=e.isTrusted});
const T=(s,w=60)=>new Promise(r=>setTimeout(r,w));
document.body.insertAdjacentHTML("beforeend",'<form id=f><input id=i required><select id=s><option>a<option>b</select><button id=b>x</button></form><div id=sc style="height:50px;overflow:auto"><div style="height:900px">x</div></div><details id=d><summary>s</summary>x</details><dialog id=dl>x</dialog><img id=im><style>@keyframes k{from{opacity:0}}#an{animation:k 30ms}#tr{transition:opacity 30ms}</style><p id=an>a</p><p id=tr>t</p>');
const $=(x)=>document.getElementById(x);
note("window message",window,"message");postMessage(1,"*");
const mc=new MessageChannel();note("port message",mc.port1,"message");mc.port1.start();mc.port2.postMessage(1);
const b1=new BroadcastChannel("q"),b2=new BroadcastChannel("q");note("broadcast",b1,"message");b2.postMessage(1);
const w=new Worker(URL.createObjectURL(new Blob(["onmessage=e=>postMessage(e.isTrusted)"])));note("worker message",w,"message");w.addEventListener("message",e=>out["in worker"]=e.data);w.postMessage(1);
const ac=new AbortController;note("abort",ac.signal,"abort");ac.abort();
note("focus",$("i"),"focus");note("focusin",$("i"),"focusin");note("blur",$("i"),"blur");$("i").focus();$("i").blur();
note("invalid",$("i"),"invalid");$("f").checkValidity();
note("reset",$("f"),"reset");$("f").reset();
$("f").addEventListener("submit",e=>e.preventDefault());note("submit",$("f"),"submit");$("i").value="x";$("f").requestSubmit();
note("click()",$("b"),"click");$("b").click();
note("made",$("b"),"made");$("b").dispatchEvent(new Event("made"));
note("scroll",$("sc"),"scroll");$("sc").scrollTop=50;
note("dialog close",$("dl"),"close");$("dl").showModal();$("dl").close();
const im2=new Image;note("img error",im2,"error");im2.src="data:image/png,x";
note("animationend",$("an"),"animationend");note("transitionend",$("tr"),"transitionend");
$("tr").offsetWidth;$("tr").style.opacity=0;
note("hashchange",window,"hashchange");location.hash="z";
const x=new XMLHttpRequest;note("xhr load",x,"load");note("xhr ready",x,"readystatechange");x.open("GET","/");x.send();
const fr=new FileReader;note("reader load",fr,"load");fr.readAsText(new Blob(["x"]));
const ifr=document.createElement("iframe");note("iframe load",ifr,"load");ifr.srcdoc="x";document.body.append(ifr);
const sr=document.createElement("div");sr.attachShadow({mode:"open"}).innerHTML="<slot></slot>";document.body.append(sr);note("slotchange",sr.shadowRoot.firstChild,"slotchange");sr.append("x");
note("selectionchange",document,"selectionchange");getSelection().selectAllChildren(document.body);
note("rejection",window,"unhandledrejection");Promise.reject(1);
note("error",window,"error");setTimeout(()=>{throw new Error("e")});
const sc=document.createElement("script");note("script load",sc,"load");sc.src="data:text/javascript,1";document.head.append(sc);
const rq=indexedDB.open("t1");note("idb success",rq,"success");note("idb upgrade",rq,"upgradeneeded");
const re=new Event("again");let seen=null;addEventListener("message",e=>{if(seen===null){seen=1;setTimeout(()=>{const t=new EventTarget;t.addEventListener("message",q=>out["sent again by a script"]=q.isTrusted);t.dispatchEvent(e)})}});
await T(0,900);
return JSON.stringify(out,Object.keys(out).sort(),1);
})().then((s) => document.title = s, (e) => document.title = "failed " + e)</script>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, page)
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL, Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := "-"
	for end := time.Now().Add(10 * time.Second); got == "-" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		got, _ = p.EvalV8(t.Context(), "document.title")
	}
	var trusted map[string]bool
	if err := json.Unmarshal([]byte(got), &trusted); err != nil {
		t.Fatal(got, err)
	}
	if len(trusted) != 32 {
		t.Errorf("%d kinds of events came, want 32: %s", len(trusted), got)
	}
	for k, v := range trusted {
		if want := k != "click()" && k != "made" && k != "sent again by a script"; v != want {
			t.Errorf("%s: isTrusted is %v", k, v)
		}
	}
}
