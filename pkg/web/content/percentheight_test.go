package content

import (
	"fmt"
	"strings"
	"testing"
)

// Heights in percent go by the height that a box gets, also where a largest or
// a least one changes what it was set to, as Chrome says it.
func TestPercentOfLimitedHeight(t *testing.T) {
	for _, c := range [][2]string{
		{`<!doctype html><style>body{margin:0}.f{display:inline-grid;height:52px;width:400px;grid-template-areas:'a b c' 'd d d';grid-template-columns:48px minmax(0,1fr) 52px;align-items:center}.i{height:100%;max-height:24px;width:24px;grid-area:c}.i>div{height:100%}svg{height:100%;width:100%}.a{grid-area:a;height:36px}.t{grid-area:b;height:36px}.b svg{width:auto}.r .i{position:relative}.n>div{height:auto}</style><div id=h></div><pre id=o></pre><script>
const S='<svg width="24" height="24" viewBox="0 0 24 24"></svg>',W='<svg width="17" height="24" viewBox="0 0 17 24"></svg>',V='<svg viewBox="0 0 24 24"></svg>';
const C=[['',S],['',` + "`" + `<div>${S}</div>` + "`" + `],['',` + "`" + `<div>${W}</div>` + "`" + `],['n',` + "`" + `<div>${S}</div>` + "`" + `],['b',` + "`" + `<div>${S}</div>` + "`" + `],['b',W],['',V],['',` + "`" + `<div>${V}</div>` + "`" + `],['n',` + "`" + `<div><div>${W}</div></div>` + "`" + `],['',` + "`" + `<div><img width=24 height=24 style="height:100%;width:100%"></div>` + "`" + `]];
const R=[];for(const ex of ['','height:100%;','height:auto;'])for(const [c,x] of C){const d=document.createElement('div');d.style.cssText='height:52px;margin-bottom:9px';d.innerHTML=` + "`" + `<div class="f ${c}" style="${ex}"><div class=a></div><div class=t></div><div class=i>${x}</div></div>` + "`" + `;h.append(d);const f=d.firstChild,t=f.getBoundingClientRect().top;R.push('=> '+getComputedStyle(f).gridTemplateRows.replace(/[\d.]+px/g,m=>Math.round(parseFloat(m)*10)/10)+' '+[...f.querySelectorAll('.a,.i,svg,img')].map(e=>{const r=e.getBoundingClientRect();return [r.top-t,r.width,r.height].map(v=>Math.round(v*10)/10).join()}).join(' '))}
o.textContent=R.join('\n')</script>`, `=> 44 8 4,48,36 10,24,24 10,24,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 38 14 19,48,0 7,24,24 7,24,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 44 8 4,48,36 10,24,24 10,17,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 38 14 19,48,0 7,24,24 7,24,33.9
=> 44 8 4,48,36 10,24,24 10,24,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 38 14 19,48,0 7,24,24 7,24,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 44 8 4,48,36 10,24,24 10,17,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 44 8 4,48,36 10,24,24 10,24,24
=> 38 14 19,48,0 7,24,24 7,24,33.9
=> 44 8 4,48,36 10,24,24 10,24,24
=> 36 0 0,48,36 6,24,24 6,24,24
=> 36 0 0,48,36 6,24,24 6,24,24
=> 36 0 0,48,36 6,24,24 6,24,24
=> 24 0 12,48,0 0,24,24 0,24,24
=> 36 0 0,48,36 6,24,24 6,24,24
=> 36 0 0,48,36 6,24,24 6,17,24
=> 36 0 0,48,36 6,24,24 6,24,24
=> 36 0 0,48,36 6,24,24 6,24,24
=> 24 0 12,48,0 0,24,24 0,24,33.9
=> 36 0 0,48,36 6,24,24 6,24,24`},
		{`<!doctype html><style>body{margin:0}.w{height:200px;width:300px;position:relative;margin-bottom:5px}</style><div id=h></div><pre id=o></pre><script>
const P=['height:100%;max-height:50px','height:150px;max-height:50px','height:20px;min-height:60px','height:50%;max-height:25%','height:100%;max-height:50px;box-sizing:border-box;padding:5px;border:2px solid','height:150px;max-height:40px;min-height:70px','max-height:50px','min-height:50px','height:150px;max-height:50px;position:relative','height:150px;max-height:50px;overflow:hidden','width:100px;aspect-ratio:1;max-height:50px','position:absolute;height:100%;max-height:50px;width:100px','position:absolute;top:0;bottom:0;max-height:50px;width:100px'];
const I=['<p style="margin:0;height:100%"></p>','<p style="margin:0;height:50%"></p>','<p style="position:absolute;top:0;bottom:0;margin:0"></p>','<p style="margin:0;height:120px"></p>'];const D=['block','flex','grid','inline-block'];
const R=[];for(const d of D)for(const p of P){const l=[];for(const i of I){const w=document.createElement('div');w.className='w';w.innerHTML=` + "`" + `<div style="display:${d};${p}">${i}</div>` + "`" + `;h.append(w);const b=w.firstChild,c=b.firstChild;l.push(b.offsetHeight+'/'+c.offsetHeight)}R.push('=> '+l.join(' '))}
o.textContent=R.join('\n')</script>`, `=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/200 50/120
=> 60/60 60/30 60/200 60/120
=> 50/50 50/25 50/200 50/120
=> 50/36 50/18 50/200 50/120
=> 70/70 70/35 70/200 70/120
=> 0/0 0/0 0/200 50/120
=> 50/0 50/0 50/200 120/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/200 50/120
=> 60/60 60/30 60/200 60/120
=> 50/50 50/25 50/200 50/120
=> 50/36 50/18 50/200 50/120
=> 70/70 70/35 70/200 70/120
=> 0/0 0/0 0/200 50/120
=> 50/0 50/0 50/200 120/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/200 50/120
=> 60/60 60/30 60/200 60/120
=> 50/50 50/25 50/200 50/120
=> 50/36 50/18 50/200 50/120
=> 70/70 70/35 70/200 70/120
=> 0/0 0/0 0/200 50/120
=> 50/50 50/25 50/200 120/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/200 50/120
=> 60/60 60/30 60/200 60/120
=> 50/50 50/25 50/200 50/120
=> 50/36 50/18 50/200 50/120
=> 70/70 70/35 70/200 70/120
=> 0/0 0/0 0/200 50/120
=> 50/0 50/0 50/200 120/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/200 50/120
=> 50/50 50/25 50/50 50/120
=> 50/50 50/25 50/50 50/120`},
		// Content that is taller than its block stays at the top unless it is told not to.
		{`<!doctype html><style>body{margin:0}.w{height:24px;width:100px;margin:30px 0}i{display:block;height:20px}</style><div id=h></div><pre id=o></pre><script>
const R=[];for(const a of ['center','end','flex-end','safe center','unsafe center','space-around','space-between','space-evenly','stretch','baseline','start'])for(const x of ['','overflow:hidden','display:inline-block','display:list-item','display:flow-root']){const l=[];for(const n of [1,2,3]){const w=document.createElement('div');w.className='w';w.style.cssText=x+';align-content:'+a;w.innerHTML='<i></i>'.repeat(n);h.append(w);l.push(Math.round((w.firstChild.getBoundingClientRect().top-w.getBoundingClientRect().top)*10)/10)}R.push('=> '+a+' '+l)}
for(const c of ['<div style="height:24px"></div><div style="display:inline-block;height:100%;width:100%"><div style="height:100%"></div></div>','<div style="height:24px"></div>x']){const w=document.createElement('div');w.className='w';w.style.cssText='font:16px/20px Arial;place-content:center;height:100%;max-height:24px';w.innerHTML=c;const v=document.createElement('div');v.style.height='60px';v.append(w);h.append(v);R.push('=> '+[...w.querySelectorAll('div')].map(e=>Math.round(e.getBoundingClientRect().top-w.getBoundingClientRect().top)))}
o.textContent=R.join('\n')</script>`, `=> center 2,0,0
=> center 2,0,0
=> center 2,0,0
=> center 2,0,0
=> center 2,0,0
=> end 4,0,0
=> end 4,0,0
=> end 4,0,0
=> end 4,0,0
=> end 4,0,0
=> flex-end 4,0,0
=> flex-end 4,0,0
=> flex-end 4,0,0
=> flex-end 4,0,0
=> flex-end 4,0,0
=> safe center 2,0,0
=> safe center 2,0,0
=> safe center 2,0,0
=> safe center 2,0,0
=> safe center 2,0,0
=> unsafe center 2,-8,-18
=> unsafe center 2,-8,-18
=> unsafe center 2,-8,-18
=> unsafe center 2,-8,-18
=> unsafe center 2,-8,-18
=> space-around 2,0,0
=> space-around 2,0,0
=> space-around 2,0,0
=> space-around 2,0,0
=> space-around 2,0,0
=> space-between 0,0,0
=> space-between 0,0,0
=> space-between 0,0,0
=> space-between 0,0,0
=> space-between 0,0,0
=> space-evenly 2,0,0
=> space-evenly 2,0,0
=> space-evenly 2,0,0
=> space-evenly 2,0,0
=> space-evenly 2,0,0
=> stretch 0,0,0
=> stretch 0,0,0
=> stretch 0,0,0
=> stretch 0,0,0
=> stretch 0,0,0
=> baseline 0,0,0
=> baseline 0,0,0
=> baseline 0,0,0
=> baseline 0,0,0
=> baseline 0,0,0
=> start 0,0,0
=> start 0,0,0
=> start 0,0,0
=> start 0,0,0
=> start 0,0,0
=> 0,24,24
=> 0`},
		// Items of columns, which get their height only when the column has it.
		{`<!doctype html><style>body{margin:0}.c{display:flex;flex-direction:column;width:200px;margin-bottom:5px}</style><div id=h></div><pre id=o></pre><script>
const T=['height:300px;','min-height:300px;'];
const P=['flex:1 1 0;min-height:96px','flex:1 1 0','flex:1 1 auto;height:50px;min-height:96px','flex:1 1 0;min-height:96px;aspect-ratio:4/3','flex:none;aspect-ratio:4/3','flex:1 1 0;min-height:96px;overflow:hidden','flex:0 0 40px;min-height:96px','flex:1 1 100px;max-height:150px','flex:1 1 auto;height:200px;max-height:150px','flex:1 1 20px;height:80px;min-height:96px;overflow:hidden'];
const I=['<p style="margin:0;height:100%"></p>','<p style="margin:0;height:50%;min-height:10px"></p>','<p style="margin:0;height:20px"></p>'];
const R=[];for(const t of T)for(const p of P){const l=[];for(const i of I){const w=document.createElement('div');w.className='c';w.style.cssText=t;w.innerHTML=` + "`" + `<div style="height:30px;flex:none"></div><div style="${p}">${i}</div>` + "`" + `;h.append(w);const b=w.lastChild,c=b.firstChild;l.push(Math.round(b.getBoundingClientRect().height)+'/'+Math.round(c.getBoundingClientRect().height))}R.push('=> '+l.join(' '))}
o.textContent=R.join('\n')</script>`, `=> 270/270 270/135 270/20
=> 270/270 270/135 270/20
=> 270/270 270/135 270/20
=> 270/270 270/135 270/20
=> 150/150 150/75 150/20
=> 270/270 270/135 270/20
=> 96/96 96/48 96/20
=> 150/150 150/75 150/20
=> 150/150 150/75 150/20
=> 270/270 270/135 270/20
=> 270/270 270/135 270/20
=> 270/270 270/135 270/20
=> 270/270 270/135 270/20
=> 270/270 270/135 270/20
=> 150/150 150/75 150/20
=> 270/270 270/135 270/20
=> 96/96 96/48 96/20
=> 150/150 150/75 150/20
=> 150/150 150/75 150/20
=> 270/270 270/135 270/20`},
		{`<!doctype html><style>body{margin:0}.g{display:grid;width:200px;grid-auto-rows:300px;margin-bottom:5px}.c{display:flex;flex-direction:column}img{display:block;width:100%;height:100%}b{flex:none;height:30px}</style><div id=h></div><pre id=o></pre><script>
const U="data:image/svg+xml,"+encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="40" height="80"/>');
const P=['flex:2 1 0;min-height:0','flex:1 1 0;min-height:96px;overflow:hidden','flex:1 1 0;min-height:96px;aspect-ratio:4/3;overflow:hidden','flex:3;min-height:96px;overflow:hidden;border:1px solid'];
const T=['<div class=g style="grid-auto-rows:auto;grid-template-columns:200px 9px"><a class=c style="overflow:hidden"><span class=c style="flex:1;min-height:0;overflow:hidden">#<b style="margin-top:auto;height:16px"></b></span></a><i style="height:700px"></i></div>','<div style="display:flex;height:700px"><a class=c style="width:200px"><span class=c style="flex:1;min-height:0;overflow:hidden">#</span></a></div>','<div class=g><a class=c style="overflow:hidden"><span class=c style="flex:1;min-height:0;padding:16px;gap:10px;overflow:hidden">#<b style="margin-top:auto;height:16px"></b></span></a></div>','<div class=g style="grid-auto-rows:88px;gap:16px"><a class=c style="overflow:hidden;grid-row:span 4"><span class=c style="flex:1;min-height:0;padding:16px;gap:10px;overflow:hidden">#<b style="margin-top:auto;height:16px"></b></span></a></div>','<div class=g><div class=c>#</div></div>','<div class=g><a class=c><span class=c style="flex:1;min-height:0">#</span></a></div>','<div class=g><a class=c><span class=c style="flex:1;min-height:0;padding:16px;gap:10px;overflow:hidden">#<b style="margin-top:auto;height:16px"></b></span></a></div>','<div class=c style="width:200px;height:300px">#</div>'];
const all=[];for(const t of T)for(const p of P){const w=document.createElement('div');w.innerHTML=t.replace('#',` + "`" + `<b></b><span style="display:block;${p}"><img src='${U}'></span>` + "`" + `);h.append(w);all.push(w.querySelector('img'))}
Promise.all(all.map(i=>i.decode?i.decode().catch(()=>0):0)).then(()=>{o.textContent=all.map(c=>'=> '+Math.round(c.parentNode.getBoundingClientRect().height)+'/'+Math.round(c.getBoundingClientRect().height)).join('\n')})</script>`, `=> 654/654
=> 654/654
=> 654/654
=> 654/652
=> 670/670
=> 670/670
=> 670/670
=> 670/668
=> 202/202
=> 202/202
=> 202/202
=> 202/200
=> 302/302
=> 302/302
=> 302/302
=> 302/300
=> 270/270
=> 270/270
=> 270/270
=> 270/268
=> 270/270
=> 270/270
=> 270/270
=> 270/268
=> 202/202
=> 202/202
=> 202/202
=> 202/200
=> 270/270
=> 270/270
=> 270/270
=> 270/268`},
	} {
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.org/", c[0], Options{ViewportWidth: 1000})
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.EvalV8(t.Context(), "document.getElementById('o').textContent")
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Split(fmt.Sprint(v), "\n")
		for i, want := range strings.Split(c[1], "\n") {
			if i >= len(got) || got[i] != want {
				t.Errorf("line %d: got %q, want %q", i, got[min(i, len(got)-1)], want)
			}
		}
		p.Close()
	}
}
