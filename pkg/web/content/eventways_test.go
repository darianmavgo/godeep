package content

import "testing"

// TestEventWays sends events through trees with shadow trees, slots, listeners that change the
// page and handlers in attributes, and has what each listener sees written down. The sum is
// that of what real Chromium 162 writes for the same script.
func TestEventWays(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://x.test/", `<!DOCTYPE html><body>`, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	v, err := p.EvalConsole(eventWays)
	if err != nil {
		t.Fatal(err)
	}
	if v != `"1368 -1777160308"` {
		t.Errorf("the lines and their sum are %s", v)
	}
}

const eventWays = `(() => { let seed=7; const rnd=(n)=>{seed=(seed*1103515245+12345)%2147483648;return Math.floor(seed/65536)%n;}; const out=[]; let no=0;
const nm=(n)=>n===null?'null':n===window?'window':n===document?'document':n.nodeType===11?'root of '+nm(n.host??null):n.no??n.nodeName;
const all=[];
const make=(d)=>{ const e=document.createElement(['div','p','slot','span','form','b'][rnd(6)]); e.no=++no; all.push(e); if(!rnd(3)) e.slot='s'; if(e.localName==='slot'&&rnd(2)) e.name='s';
 let to=[e]; if(['div','p','span'].includes(e.localName)&&rnd(2)){ const r=e.attachShadow({mode:rnd(2)?'open':'closed'}); all.push(r); to.push(r);} 
 for(const t of to) for(let n=d?rnd(4):0;n>0;n--) t.append(rnd(6)?make(d-1):(()=>{const x=document.createTextNode('t'); all.push(x); return x;})()); return e; };
const top=document.createElement('main'); top.no='top'; document.body.append(top); 
for(let round=0;round<40;round++){ all.length=0; no=0; top.replaceChildren(make(4),make(4)); const loose=make(3); const log=[];
 const types=['x','click','y','submit','input','focusin','slotchange'];
 const hear=(n)=>{ const type=types[rnd(5)], cap=!rnd(3), once=!rnd(5), act=rnd(14); n.addEventListener(type,(e)=>{ log.push(type+(cap?'c':'b')+nm(e.currentTarget)+'<'+nm(e.target)+'/'+e.eventPhase+(window.event===e?'w':'')+'['+e.composedPath().map(nm).join()+']'); if(act===0)e.stopPropagation(); if(act===1)e.stopImmediatePropagation(); if(act===2)e.preventDefault(); if(act===3&&n.parentNode&&n!==top&&n!==document.documentElement&&n!==document.body)n.remove(); },{capture:cap,once}); };
 for(let i=0;i<30;i++) hear(all[rnd(all.length)]); const some=[document,document.body,top].filter(()=>!round); for(const n of some) hear(n); if(!round) hear(window);
 for(let i=0;i<6;i++){ const e=all[rnd(all.length)]; if(e.setAttribute) { e.setAttribute('onclick','globalThis.L.push("on"+(this.no)+event.eventPhase+(event.target&&event.target.no))'); } } globalThis.L=log;
 for(let i=0;i<14;i++){ const t=all[rnd(all.length)], ty=types[rnd(5)], ev=new Event(ty,{bubbles:!!rnd(4),composed:!!rnd(2),cancelable:!!rnd(2)}); log.push('>'+ty+nm(t)+ev.bubbles+ev.composed); const r=t.dispatchEvent(ev); log.push(r+nm(ev.target)+nm(ev.currentTarget)+ev.eventPhase+ev.composedPath().length+ev.defaultPrevented+ev.cancelBubble); }
 out.push(log.join('\n')); }
const s = out.join('\n'); let h = 0; for (let i = 0; i < s.length; i++) h = h * 31 + s.charCodeAt(i) | 0; return s.split('\n').length + ' ' + h; })()`
