package content

import (
	"bytes"
	_ "embed"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

//go:embed testdata/vp8.webm
var vp8WebM []byte

// What a SourceBuffer does step by step, in Chrome's words: the page wrote the
// same there, but that one long range ended at 6.6 for a moment.
func TestSourceBuffer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m/vp8.webm" {
			http.ServeContent(w, r, "vp8.webm", time.Time{}, bytes.NewReader(vp8WebM))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(sourceBufferPage))
	}))
	defer srv.Close()
	p, err := Load(t.Context(), srv.URL+"/", fetch.New())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !strings.HasSuffix(got, "done"); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		if got, err = p.EvalV8(t.Context(), `log.join("\n")`); err != nil {
			t.Fatal(err)
		}
	}
	g, w := strings.Split(got, "\n"), strings.Split(sourceBufferLog, "\n")
	for i := range max(len(g), len(w)) {
		if i >= len(g) || i >= len(w) || strings.TrimSpace(g[i]) != w[i] {
			t.Fatalf("line %d differs from Chrome's; got\n%s", i+1, got)
		}
	}
}

const sourceBufferPage = `<!doctype html><body><video id=v width=320 height=240></video><script>
const log=[]; const L=(...s)=>log.push(s.join(" "));
const v=document.querySelector("video");
(async()=>{
 const data=new Uint8Array(await (await fetch("m/vp8.webm")).arrayBuffer());
 const ms=new MediaSource(); const type='video/webm; codecs="vp8"';
 v.src=URL.createObjectURL(ms); L(ms.readyState); await new Promise(r=>ms.addEventListener("sourceopen",r,{once:true}));
 let b=ms.addSourceBuffer(type); const ev=(o,e)=>new Promise(r=>o.addEventListener(e,r,{once:true})); const up=()=>ev(b,"updateend");
 const R=(r)=>{let s="";for(let i=0;i<r.length;i++)s+=r.start(i).toFixed(1)+"-"+r.end(i).toFixed(1)+" ";return s};
 const T=async(n,f)=>{try{const r=await f();L(n,"ok",r)}catch(e){L(n,e.name)}};
 let first=0; for(let i=0;i<data.length-4;i++) if(data[i]==0x1f&&data[i+1]==0x43&&data[i+2]==0xb6&&data[i+3]==0x75){first=i;break}
 for (const e of ["updatestart","update","updateend","abort","error"]) b.addEventListener(e,()=>L(e,b.updating));
 L(ms.activeSourceBuffers.length,ms.sourceBuffers[0]===b);
 b.appendBuffer(data.subarray(0,first)); await T("again",()=>b.appendBuffer(data)); await up(); v.readyState||await ev(v,"loadedmetadata"); L("init",ms.duration.toFixed(1),v.readyState,ms.activeSourceBuffers.length,R(v.seekable));
 b.appendBuffer(data.subarray(first)); b.abort(); await up(); L("aborted",R(b.buffered)==""||"some");
 b.appendBuffer(data.subarray(first)); await up(); L(R(b.buffered));
 await T("offset",()=>{b.timestampOffset=NaN}); await T("window",()=>{b.appendWindowEnd=0}); await T("remove",()=>b.remove(3,2)); await T("duration",()=>{ms.duration=1});
 b.remove(1,Infinity); await up(); L(R(b.buffered));
 b.mode="sequence"; b.appendBuffer(data.subarray(first)); await up(); L(R(b.buffered),b.timestampOffset.toFixed(1));
 b.mode="segments"; b.timestampOffset=5; b.appendWindowStart=5.5; b.appendWindowEnd=6.5; b.appendBuffer(data.subarray(first)); await up(); L(R(b.buffered));
 b.abort(); L(b.appendWindowStart,b.appendWindowEnd);
 ms.setLiveSeekableRange(1,20); L(R(v.seekable)); ms.duration=Infinity; L(R(v.seekable),v.duration); ms.clearLiveSeekableRange(); L(R(v.seekable));
 ms.endOfStream(); L(ms.readyState,ms.duration.toFixed(1)); b.timestampOffset=0; L(ms.readyState);
 b.appendBuffer(new Uint8Array(100).fill(7)); await ev(v,"error"); L(v.error.code,ms.readyState);
 ms.sourceBuffers.addEventListener("removesourcebuffer",()=>L("removed")); v.removeAttribute("src"); v.load(); await ev(ms,"sourceclose"); L(ms.readyState,ms.duration,ms.sourceBuffers.length); await T("buffered",()=>b.buffered);
 L("done");
})().catch(e=>L("ERR "+e+(v.error?v.error.message:"")));
</script>
`

const sourceBufferLog = `closed
0 true
again InvalidStateError
updatestart true
update false
updateend false
init 2.0 1 1 0.0-2.0
updatestart false
abort false
updateend false
aborted true
updatestart true
update false
updateend false
0.0-2.0
offset TypeError
window TypeError
remove TypeError
duration InvalidStateError
updatestart true
update false
updateend false
0.0-1.0
updatestart true
update false
updateend false
0.0-1.0 2.0-4.0  2.0
updatestart true
update false
updateend false
0.0-1.0 2.0-4.0 6.0-6.5
0 Infinity
0.0-6.5
0.0-20.0  Infinity
0.0-6.5
ended 6.5
open
updatestart true
error false
updateend false
3 ended
removed
closed NaN 0
buffered InvalidStateError
done`

// A page that asks for protected video hears what a Chromium without a module
// for it says: only Clear Key can be had.
func TestNoProtectedVideo(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.com/", `<video id=v></video><script>
		out = [];
		(async () => {
			const c = [{ initDataTypes: ["cenc"], videoCapabilities: [{ contentType: 'video/webm; codecs="vp8"' }] }];
			for (const a of [["com.widevine.alpha", c], ["org.w3.clearkey", c], ["", c], ["org.w3.clearkey", []], ["org.w3.clearkey"]])
				await navigator.requestMediaKeySystemAccess(...a).then(() => out.push("ok"), (e) => out.push(e.name + ": " + e.message.replace(/.*Navigator': /, "")));
			const video = { contentType: 'video/webm; codecs="vp8"', width: 640, height: 360, bitrate: 1e6, framerate: 30 };
			for (const more of [{}, { keySystemConfiguration: { keySystem: "org.w3.clearkey" } }]) {
				const r = await navigator.mediaCapabilities.decodingInfo({ type: "media-source", video, ...more });
				out.push(r.supported + " " + r.powerEfficient + " " + (r.keySystemAccess && r.keySystemAccess.keySystem));
			}
			await v.setMediaKeys(null);
			out.push(v.mediaKeys + " " + v.onencrypted + " " + v.onwaitingforkey);
			await v.setMediaKeys({}).catch((e) => out.push(e.name));
		})();
	</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = `NotSupportedError: Unsupported keySystem or supportedConfigurations.
ok
TypeError: The keySystem parameter is empty.
TypeError: The supportedConfigurations parameter is empty.
TypeError: 2 arguments required, but only 1 present.
true false null
true false org.w3.clearkey
null null null
TypeError`
	if got, err := p.EvalV8(t.Context(), `out.join("\n")`); err != nil || got != want {
		t.Errorf("%v\n%s", err, got)
	}
}
