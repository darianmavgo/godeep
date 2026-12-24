package content

import (
	"strings"
	"testing"
	"time"
)

// The timelines of scripts. What is wanted is what Chromium 162 gave for this
// page, except that it only knows the first time in the next frame.
func TestScriptTimelines(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", scriptTimelines, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetViewport(1000, 700)
	p.ShowMotion()
	p.LayoutBox(1000, nil)
	if err := p.Eval(scriptTimelinesDo, "test"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); p.Title != "done" && time.Now().Before(end); time.Sleep(4 * time.Millisecond) {
		p.LayoutBox(1000, nil)
		p.Tick()
	}
	out := p.Doc.ByID("out")
	if out == nil {
		t.Fatal("it isn't done")
	}
	got, want := strings.Split(strings.TrimSpace(out.TextContent()), "\n"), strings.Split(strings.TrimSpace(scriptTimelinesWant), "\n")
	for i := range max(len(got), len(want)) {
		var g, w string
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("\n got %s\nwant %s", g, w)
		}
	}
}

const scriptTimelines = `<!doctype html><style>body{margin:0}#s{width:200px;height:100px;overflow:auto}#in{height:1100px;position:relative}#v{position:absolute;top:500px;width:50px;height:50px}#t{width:100px;height:10px}</style>
<div id=s><div id=in><div id=v></div></div></div><div id=t></div><div id=plain></div>`

const scriptTimelinesDo = `const log=[], tr=f=>{try{return f()}catch(e){return e.name+": "+e.message}}, u=v=>v===null?"null":v instanceof CSSUnitValue?+v.value.toFixed(3)+v.unit:typeof v==="number"?+v.toFixed(3):typeof v==="object"&&v.rangeName?v.rangeName+" "+u(v.offset):String(v);
const say=(n,...a)=>log.push(n+": "+a.map(u).join(" | "));
const frames=n=>new Promise(r=>{const f=()=>n--?requestAnimationFrame(f):r();f()});
const op=()=>+(+getComputedStyle(t).opacity).toFixed(3);
(async()=>{
 const st=new ScrollTimeline({source:s}), vt=new ViewTimeline({subject:v}), vi=new ViewTimeline({subject:v,inset:"10px 20px"}), va=new ViewTimeline({subject:v,axis:"y",inset:[new CSSUnitValue(10,"px"),"auto"]});
 say("start",st.currentTime,st.duration,st.axis,st.source===s,vt.currentTime,vt.startOffset,vt.endOffset,vt.source===s,vt.subject===v,vi.startOffset,vi.endOffset,va.startOffset,va.endOffset,vt.duration);
 const d=new ScrollTimeline(); say("default",d.source===document.documentElement,d.currentTime,d.axis,new ScrollTimeline({source:plain}).currentTime,new ScrollTimeline({source:null}).currentTime,new ViewTimeline({subject:document.createElement("p")}).currentTime);
 for(const [n,f] of Object.entries({noSubject:()=>new ViewTimeline({}),noArg:()=>new ViewTimeline(),axis:()=>new ScrollTimeline({axis:"z"}),inset:()=>new ViewTimeline({subject:v,inset:"foo"}),source:()=>new ScrollTimeline({source:1}),empty:()=>new ViewTimeline({subject:v,inset:[]}),str:()=>new ViewTimeline({subject:v,inset:["x"]})})) say(n,tr(()=>(f(),"ok")));
 say("what",Object.prototype.toString.call(st),Object.prototype.toString.call(vt),ScrollTimeline.length,ViewTimeline.length,Object.keys(ScrollTimeline.prototype).join(),Object.keys(ViewTimeline.prototype).join(),vt instanceof AnimationTimeline);
 say("unit",String(new CSSUnitValue(5,"%")),new CSSUnitValue(5,"PX").unit,tr(()=>new CSSUnitValue(1,"foo")),tr(()=>new CSSUnitValue("a","px")),tr(()=>new CSSUnitValue(1)));
 const a=t.animate({opacity:[0,1]},{timeline:st,fill:"both"}); a.onfinish=e=>say("finish",e.currentTime,e.timelineTime,a.playState);
 await a.ready; await frames(3);
 const all=n=>{const c=a.effect.getComputedTiming();say(n,s.scrollTop,op(),a.playState,a.currentTime,a.startTime,c.progress,c.localTime,c.duration,c.endTime,c.activeDuration,a.timeline===st,a.rangeStart,a.rangeEnd,a.overallProgress)};
 all("at 0");
 for(const y of [250,500,1000,900]){s.scrollTop=y;await frames(4);all("at "+y)}
 a.pause();await frames(3);all("paused");s.scrollTop=100;await frames(3);all("paused, scrolled");
 say("set number",tr(()=>{a.currentTime=5;return"ok"}),tr(()=>{a.startTime=5;return"ok"}));
 a.currentTime=new CSSUnitValue(40,"percent");await frames(3);all("held at 40");
 a.play();await frames(3);all("play");
 a.reverse();await frames(3);all("reverse");
 a.cancel();await frames(2);all("cancel");
 const b=t.animate({opacity:[0,1]},{timeline:vt,rangeStart:"entry 0%",rangeEnd:"exit 100%",duration:1000,delay:1000,fill:"both"});
 const bb=n=>{const c=b.effect.getComputedTiming();say(n,op(),b.playState,b.currentTime,b.startTime,c.progress,c.localTime,c.delay,c.duration,c.endTime,b.rangeStart,b.rangeEnd,vt.currentTime)};
 for(const y of [390,450,475,500,560]){s.scrollTop=y;await frames(4);bb("view "+y)}
 b.rangeStart="contain";b.rangeEnd={rangeName:"contain",offset:new CSSUnitValue(50,"percent")};s.scrollTop=460;await frames(4);bb("contain");
 say("bad range",tr(()=>{b.rangeStart="foo 1%";return"ok"}));
 b.cancel();
 const n=t.animate({opacity:[0,1]},{timeline:new ScrollTimeline({source:plain})});await frames(3);say("inactive",n.playState,n.currentTime,n.startTime,op());n.cancel();
 const z=t.animate({opacity:[0,1]},{duration:1000});say("time",typeof z.currentTime,z.rangeStart,z.rangeEnd,z.timeline===document.timeline);z.cancel();
 document.body.innerHTML="<pre id=out></pre>";out.textContent=log.join("\n");document.title="done";
})().catch(e=>{document.body.innerHTML="<pre id=out></pre>";out.textContent=log.join("\n")+"\nFAILED "+e+e.stack;document.title="done"});`

const scriptTimelinesWant = `
start: 0percent | 100percent | block | true | -266.667percent | 400px | 550px | true | true | 420px | 540px | 400px | 540px | 100percent
default: true | null | block | null | null | null
noSubject: TypeError: Failed to construct 'ViewTimeline': Missing subject in ViewTimelineOptions
noArg: TypeError: Failed to construct 'ViewTimeline': 1 argument required, but only 0 present.
axis: TypeError: Failed to construct 'ScrollTimeline': Failed to read the 'axis' property from 'ScrollTimelineOptions': The provided value 'z' is not a valid enum value of type ScrollAxis.
inset: TypeError: Failed to construct 'ViewTimeline': Invalid inset
source: TypeError: Failed to construct 'ScrollTimeline': Failed to read the 'source' property from 'ScrollTimelineOptions': Failed to convert value to 'Element'.
empty: TypeError: Failed to construct 'ViewTimeline': Invalid inset
str: TypeError: Failed to construct 'ViewTimeline': inset must be CSSNumericValue or auto
what: [object ScrollTimeline] | [object ViewTimeline] | 0 | 1 | source,axis | subject,startOffset,endOffset | true
unit: 5% | px | TypeError: Failed to construct 'CSSUnitValue': Invalid unit: foo | TypeError: Failed to construct 'CSSUnitValue': The provided double value is non-finite. | TypeError: Failed to construct 'CSSUnitValue': 2 arguments required, but only 1 present.
at 0: 0 | 0 | running | 0percent | 0percent | 0 | 0percent | 100percent | 100percent | 100percent | true | normal | normal | 0
at 250: 250 | 0.25 | running | 25percent | 0percent | 0.25 | 25percent | 100percent | 100percent | 100percent | true | normal | normal | 0.25
at 500: 500 | 0.5 | running | 50percent | 0percent | 0.5 | 50percent | 100percent | 100percent | 100percent | true | normal | normal | 0.5
finish: 100percent | 100percent | finished
at 1000: 1000 | 1 | finished | 100percent | 0percent | 1 | 100percent | 100percent | 100percent | 100percent | true | normal | normal | 1
at 900: 900 | 0.9 | running | 90percent | 0percent | 0.9 | 90percent | 100percent | 100percent | 100percent | true | normal | normal | 0.9
paused: 900 | 0.9 | paused | 90percent | null | 0.9 | 90percent | 100percent | 100percent | 100percent | true | normal | normal | 0.9
paused, scrolled: 100 | 0.9 | paused | 90percent | null | 0.9 | 90percent | 100percent | 100percent | 100percent | true | normal | normal | 0.9
set number: TypeError: Failed to set the 'currentTime' property on 'Animation': Invalid currentTime. Setting currentTime using absolute time values is not supported for progress based animations. | TypeError: Failed to set the 'startTime' property on 'Animation': Invalid startTime. Setting startTime using absolute time values is not supported for progress based animations.
held at 40: 100 | 0.4 | paused | 40percent | null | 0.4 | 40percent | 100percent | 100percent | 100percent | true | normal | normal | 0.4
play: 100 | 0.1 | running | 10percent | 0percent | 0.1 | 10percent | 100percent | 100percent | 100percent | true | normal | normal | 0.1
reverse: 100 | 0.9 | running | 90percent | 100percent | 0.9 | 90percent | 100percent | 100percent | 100percent | true | normal | normal | 0.9
cancel: 100 | 1 | idle | null | null | null | null | 100percent | 100percent | 100percent | true | normal | normal | null
view 390: 0 | running | -6.667percent | 0percent | 0 | -6.667percent | 1000 | 50percent | 100percent | entry 0percent | exit 100percent | -6.667percent
view 450: 0 | running | 33.333percent | 0percent | 0 | 33.333percent | 1000 | 50percent | 100percent | entry 0percent | exit 100percent | 33.333percent
view 475: 0 | running | 50percent | 0percent | 0 | 50percent | 1000 | 50percent | 100percent | entry 0percent | exit 100percent | 50percent
view 500: 0.333 | running | 66.667percent | 0percent | 0.333 | 66.667percent | 1000 | 50percent | 100percent | entry 0percent | exit 100percent | 66.667percent
view 560: 1 | finished | 100percent | 0percent | 1 | 100percent | 1000 | 50percent | 100percent | entry 0percent | exit 100percent | 106.667percent
contain: 0 | running | 6.667percent | 33.333percent | 0 | 6.667percent | 1000 | 8.333percent | 16.667percent | contain 0percent | contain 50percent | 40percent
bad range: TypeError: Failed to set the 'rangeStart' property on 'Animation': Animation range must be a name <length-percent> pair
inactive: running | null | 0percent | 1
time: number | normal | normal | true
`
