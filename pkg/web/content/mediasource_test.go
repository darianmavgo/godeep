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

const sourceBufferLog = `v.loadstart rs0 dNaN t0
ms.sourceopen
init dur 6.552 active 1 seekable 0.000-6.552
v.durationchange rs1 d6.55 t0
v.resize rs1 d6.55 t0
v.loadedmetadata rs1 d6.55 t0
all 0.000-6.532 el 0.000-6.532 6.552
removed 0.000-1.005 6.552
set 1 1
v.durationchange rs1 d1.00 t0
changed 1
eos 1 0.000-1.000 el 0.000-1.000
ms.sourceended
v.play rs1 d1.00 t0
v.waiting rs1 d1.00 t0
v.loadeddata rs4 d1.00 t0
v.canplay rs4 d1.00 t0
v.playing rs4 d1.00 t0
v.canplaythrough rs4 d1.00 t0
v.pause rs4 d1.00 t+
v.ended rs4 d1.00 t+
ended at 1.000 1.000true
again 0falsefalse
v.seeking rs1 d1.00 t0
v.play rs1 d1.00 t0
v.waiting rs1 d1.00 t0
moves
done
v.seeked rs4 d1.00 t0
v.canplay rs4 d1.00 t0
v.playing rs4 d1.00 t0
v.canplaythrough rs4 d1.00 t0
v.pause rs4 d1.00 t+
v.ended rs4 d1.00 t+
no durationchange
no ended
no timeupdate`
