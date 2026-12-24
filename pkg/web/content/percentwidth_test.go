package content

import (
	"fmt"
	"strings"
	"testing"
)

// Margins, paddings and limits in percent are parts of the whole flex box, and
// nothing in a box that is as wide as what is in it, as Chrome says it.
func TestPercentOfWidth(t *testing.T) {
	for _, c := range [][2]string{
		{`<!doctype html><style>body{margin:0}.w{width:400px;margin-bottom:5px}</style><div id=h></div><pre id=o></pre><script>
const F=['display:flex','display:flex;flex-wrap:wrap','display:flex;flex-direction:column','display:grid;grid-template-columns:1fr 1fr','display:inline-flex','display:flex;flex-direction:row-reverse','display:flex;justify-content:space-between','display:block'];
const I=['width:50%;margin-left:10%','flex:1;margin:0 5%','flex:0 1 50%;margin-right:10%','padding:0 10%','flex:1 1 0;padding-left:10%;margin-left:-5%','width:60%;margin:5% 10%;flex-shrink:2','margin-left:10%;max-width:30%','flex:none;margin-left:calc(10% + 5px)','margin:10%;width:50px;height:20px','padding:5%;box-sizing:border-box;width:50%','flex:1;min-width:20%;margin-left:2%;padding-top:10%'];
const R=[];for(const f of F)for(const i of I){const w=document.createElement('div');w.className='w';w.style.cssText+=f;w.innerHTML=` + "`" + `<div style="${i}"><p style="margin:0;height:9px;margin-left:10%"></p></div><div style="${f=='display:flex;flex-wrap:wrap'?'width:70%':'width:30%'};margin-left:5%;height:8px"></div>` + "`" + `;h.append(w);const t=w.getBoundingClientRect();R.push('=> '+[...w.children,w.querySelector('p')].map(e=>{const r=e.getBoundingClientRect();return [r.left-t.left,r.top-t.top,r.width,r.height].map(v=>Math.round(v*10)/10).join()}).join(' '))}
o.textContent=R.join('\n')</script>`, `=> 40,0,200,9 260,0,120,8 60,0,180,9
=> 20,0,220,9 280,0,120,8 42,0,198,9
=> 0,0,200,9 260,0,120,8 20,0,180,9
=> 0,0,80,9 100,0,120,8 40,0,0,9
=> -20,0,280,9 280,0,120,8 44,0,216,9
=> 40,20,192,9 292,0,108,8 59.2,20,172.8,9
=> 40,0,0,9 60,0,120,8 40,0,0,9
=> 45,0,0,9 65,0,120,8 45,0,0,9
=> 40,40,50,20 150,0,120,8 45,40,45,9
=> 0,0,200,49 220,0,120,8 36,20,144,9
=> 8,0,252,49 280,0,120,8 33.2,40,226.8,9
=> 40,0,200,9 20,9,280,8 60,0,180,9
=> 20,0,60,9 120,0,280,8 26,0,54,9
=> 0,0,200,9 20,9,280,8 20,0,180,9
=> 0,0,80,9 100,0,280,8 40,0,0,9
=> -20,0,120,9 120,0,280,8 28,0,72,9
=> 40,20,240,9 20,49,280,8 64,20,216,9
=> 40,0,0,9 60,0,280,8 40,0,0,9
=> 45,0,0,9 65,0,280,8 45,0,0,9
=> 40,40,50,20 20,100,280,8 45,40,45,9
=> 0,0,200,49 20,49,280,8 36,20,144,9
=> 8,0,92,49 120,0,280,8 17.2,40,82.8,9
=> 40,0,200,9 20,9,120,8 60,0,180,9
=> 20,0,360,9 20,9,120,8 56,0,324,9
=> 0,0,360,9 20,9,120,8 36,0,324,9
=> 0,0,400,9 20,9,120,8 72,0,288,9
=> -20,0,420,9 20,9,120,8 58,0,342,9
=> 40,20,240,9 20,49,120,8 64,20,216,9
=> 40,0,120,9 20,9,120,8 52,0,108,9
=> 45,0,355,9 20,9,120,8 80.5,0,319.5,9
=> 40,40,50,20 20,100,120,8 45,40,45,9
=> 0,0,200,49 20,49,120,8 36,20,144,9
=> 8,0,392,49 20,49,120,8 47.2,40,352.8,9
=> 20,0,100,9 210,0,60,8 30,0,90,9
=> 10,0,180,9 210,0,60,8 28,0,162,9
=> 0,0,180,9 210,0,60,8 18,0,162,9
=> 0,0,200,9 210,0,60,8 36,0,144,9
=> -10,0,210,9 210,0,60,8 29,0,171,9
=> 20,10,120,9 210,0,60,8 32,10,108,9
=> 20,0,60,9 210,0,60,8 26,0,54,9
=> 25,0,175,9 210,0,60,8 42.5,0,157.5,9
=> 20,20,50,20 210,0,60,8 25,20,45,9
=> 0,0,100,29 210,0,60,8 18,10,72,9
=> 4,0,196,29 210,0,60,8 23.6,20,176.4,9
=> 40,0,200,9 260,0,120,8 60,0,180,9
=> 20,0,220,9 280,0,120,8 42,0,198,9
=> 0,0,200,9 260,0,120,8 20,0,180,9
=> 0,0,80,9 100,0,120,8 40,0,0,9
=> -20,0,280,9 280,0,120,8 44,0,216,9
=> 40,20,192,9 292,0,108,8 59.2,20,172.8,9
=> 40,0,0,9 60,0,120,8 40,0,0,9
=> 45,0,0,9 65,0,120,8 45,0,0,9
=> 40,40,50,20 150,0,120,8 45,40,45,9
=> 0,0,200,49 220,0,120,8 36,20,144,9
=> 8,0,252,49 280,0,120,8 33.2,40,226.8,9
=> 200,0,200,9 40,0,120,8 220,0,180,9
=> 160,0,220,9 20,0,120,8 182,0,198,9
=> 160,0,200,9 40,0,120,8 180,0,180,9
=> 320,0,80,9 200,0,120,8 360,0,0,9
=> 120,0,280,9 20,0,120,8 184,0,216,9
=> 168,20,192,9 20,0,108,8 187.2,20,172.8,9
=> 400,0,0,9 240,0,120,8 400,0,0,9
=> 400,0,0,9 235,0,120,8 400,0,0,9
=> 310,40,50,20 150,0,120,8 315,40,45,9
=> 200,0,200,49 80,0,120,8 236,20,144,9
=> 148,0,252,49 20,0,120,8 173.2,40,226.8,9
=> 40,0,200,9 280,0,120,8 60,0,180,9
=> 20,0,220,9 280,0,120,8 42,0,198,9
=> 0,0,200,9 280,0,120,8 20,0,180,9
=> 0,0,80,9 280,0,120,8 40,0,0,9
=> -20,0,280,9 280,0,120,8 44,0,216,9
=> 40,20,192,9 292,0,108,8 59.2,20,172.8,9
=> 40,0,0,9 280,0,120,8 40,0,0,9
=> 45,0,0,9 280,0,120,8 45,0,0,9
=> 40,40,50,20 280,0,120,8 45,40,45,9
=> 0,0,200,49 280,0,120,8 36,20,144,9
=> 8,0,252,49 280,0,120,8 33.2,40,226.8,9
=> 40,0,200,9 20,9,120,8 60,0,180,9
=> 20,0,360,9 20,9,120,8 56,0,324,9
=> 0,0,360,9 20,9,120,8 36,0,324,9
=> 0,0,400,9 20,9,120,8 72,0,288,9
=> -20,0,420,9 20,9,120,8 58,0,342,9
=> 40,0,240,9 20,29,120,8 64,0,216,9
=> 40,0,120,9 20,9,120,8 52,0,108,9
=> 45,0,355,9 20,9,120,8 80.5,0,319.5,9
=> 40,0,50,20 20,60,120,8 45,0,45,9
=> 0,0,200,49 20,49,120,8 36,20,144,9
=> 8,0,392,49 20,49,120,8 47.2,40,352.8,9`},
		{`<!doctype html><style>body{margin:0}.w{width:400px;margin-bottom:5px}i{display:inline-block;width:50px;height:9px}</style><div id=h></div><pre id=o></pre><script>
const F=['display:inline-block','float:left','width:max-content','width:min-content','position:absolute','display:table'];
const I=['<p style="margin:0 10%"><i></i></p>','<p style="margin:0;padding:0 10%"><i></i></p>','<p style="margin:0;padding:0 calc(10% + 4px)"><i></i></p>','<p style="margin:0 calc(10% + 4px)"><i></i></p>','<span style="padding:0 10%"><i></i></span>','<span style="margin:0 10%"><i></i></span>','<i style="margin-left:10%"></i>','<i style="padding-left:10%"></i>','<div style="display:flex"><i style="margin-left:10%"></i><i style="padding-left:10%;flex:none"></i></div>','<div style="display:grid"><i style="margin-left:10%"></i></div>','<div style="display:flex;padding:0 5%"><div style="padding:0 5%"><i></i></div></div>','<i style="float:left;margin-right:10%"></i>'];
const R=[];for(const f of F)for(const i of I){const w=document.createElement('div');w.className='w';w.style.position='relative';w.style.overflow='hidden';w.innerHTML=` + "`" + `<div style="${f}">${i}</div>` + "`" + `;h.append(w);R.push('=> '+Math.round(w.firstChild.getBoundingClientRect().width*10)/10)}
o.textContent=R.join('\n')</script>`, `=> 50
=> 50
=> 58
=> 58
=> 50
=> 50
=> 50
=> 50
=> 100
=> 50
=> 50
=> 50
=> 50
=> 50
=> 58
=> 58
=> 50
=> 50
=> 50
=> 50
=> 100
=> 50
=> 50
=> 50
=> 50
=> 50
=> 58
=> 58
=> 50
=> 50
=> 50
=> 50
=> 100
=> 50
=> 50
=> 50
=> 50
=> 50
=> 58
=> 58
=> 50
=> 50
=> 50
=> 50
=> 100
=> 50
=> 50
=> 50
=> 50
=> 50
=> 58
=> 58
=> 50
=> 50
=> 50
=> 50
=> 100
=> 50
=> 50
=> 50
=> 50
=> 50
=> 58
=> 58
=> 50
=> 50
=> 50
=> 50
=> 100
=> 50
=> 50
=> 50`},
		{`<!doctype html><style>body{margin:0}.w{width:400px;margin-bottom:5px;position:relative;overflow:hidden}i{display:inline-block;width:50px;height:9px}</style><div id=h></div><pre id=o></pre><script>
const F=['display:inline-block','float:left','width:min-content','position:absolute','display:inline-flex','display:inline-grid'];
const I=['<p style="margin:0;width:50%"><i></i><i></i></p>','<p style="margin:0;width:50%;min-width:20%"><i></i> <i></i></p>','<p style="margin:0;max-width:20%"><i></i> <i></i></p>','<p style="margin:0;min-width:50%"><i></i></p>','<p style="margin:0;width:calc(50% + 10px)"><i></i></p>','<b style="display:inline-block;width:50%"><i></i> <i></i></b>','<b style="display:inline-block;max-width:10%"><i></i> <i></i></b>','<div style="display:flex"><b style="width:50%"><i></i></b><b style="flex:0 0 25%"><i></i></b></div>','<div style="display:grid"><b style="width:50%"><i></i></b></div>','<b style="float:left;width:30%"><i></i></b><b style="float:left;width:30%"><i></i></b>','<div style="width:100%;padding:0 10px"><i></i></div>','<b style="display:block;width:100%;box-sizing:border-box;padding:0 7px"><i></i></b>'];
const R=[];for(const f of F)for(const i of I){const w=document.createElement('div');w.className='w';w.innerHTML=` + "`" + `<div style="${f}">${i}</div>` + "`" + `;h.append(w);R.push('=> '+I.indexOf(i)+' '+Math.round(w.firstChild.getBoundingClientRect().width))}
o.textContent=R.join('\n')</script>`, `=> 0 100
=> 1 104
=> 2 104
=> 3 50
=> 4 50
=> 5 104
=> 6 104
=> 7 100
=> 8 50
=> 9 100
=> 10 70
=> 11 64
=> 0 100
=> 1 104
=> 2 104
=> 3 50
=> 4 50
=> 5 104
=> 6 104
=> 7 100
=> 8 50
=> 9 100
=> 10 70
=> 11 64
=> 0 50
=> 1 50
=> 2 50
=> 3 50
=> 4 50
=> 5 50
=> 6 50
=> 7 100
=> 8 50
=> 9 50
=> 10 70
=> 11 64
=> 0 100
=> 1 104
=> 2 104
=> 3 50
=> 4 50
=> 5 104
=> 6 104
=> 7 100
=> 8 50
=> 9 100
=> 10 70
=> 11 64
=> 0 100
=> 1 104
=> 2 104
=> 3 50
=> 4 50
=> 5 104
=> 6 104
=> 7 100
=> 8 50
=> 9 100
=> 10 70
=> 11 64
=> 0 100
=> 1 104
=> 2 104
=> 3 50
=> 4 50
=> 5 104
=> 6 104
=> 7 100
=> 8 50
=> 9 50
=> 10 70
=> 11 64`},
		{`<!doctype html><style>body{margin:0}.w{width:400px;margin-bottom:5px;position:relative;overflow:hidden}</style><div id=h></div><pre id=o></pre><script>
const U="data:image/svg+xml,"+encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="600" height="30"/>'),V=U.replace('600','90');
const F=['display:inline-block','float:left','position:absolute','display:inline-flex','display:inline-grid'];
const I=[` + "`" + `<canvas width=600 height=30 style="max-width:100%">` + "`" + `,` + "`" + `<canvas width=600 height=30 style="max-width:100%;display:block">` + "`" + `,` + "`" + `<canvas width=90 height=30 style="max-width:100%">` + "`" + `,` + "`" + `<canvas width=90 height=30 style="max-width:50%;display:block">` + "`" + `,` + "`" + `<canvas width=90 height=30 style="width:100%">` + "`" + `,` + "`" + `<canvas width=90 height=30 style="width:100%;display:block">` + "`" + `,` + "`" + `<p style="margin:0;max-width:30%"><canvas width=90 height=30></p>` + "`" + `,` + "`" + `<canvas width=90 height=30 style="min-width:50%">` + "`" + `];
const all=[];for(const f of F)for(const i of I){const w=document.createElement('div');w.className='w';w.innerHTML=` + "`" + `<div style="${f}">${i}</div>` + "`" + `;h.append(w);all.push(w.firstChild)}
Promise.all([...[]].map(i=>i.decode?i.decode().catch(()=>0):0)).then(()=>{o.textContent=all.map((e,k)=>'=> '+k+' '+Math.round(e.getBoundingClientRect().width)+' '+Math.round(e.querySelector('canvas').getBoundingClientRect().width)).join('\n')})</script>`, `=> 0 400 400
=> 1 400 400
=> 2 90 90
=> 3 90 45
=> 4 90 90
=> 5 90 90
=> 6 90 90
=> 7 90 90
=> 8 400 400
=> 9 400 400
=> 10 90 90
=> 11 90 45
=> 12 90 90
=> 13 90 90
=> 14 90 90
=> 15 90 90
=> 16 400 400
=> 17 400 400
=> 18 90 90
=> 19 90 45
=> 20 90 90
=> 21 90 90
=> 22 90 90
=> 23 90 90
=> 24 400 400
=> 25 400 400
=> 26 90 90
=> 27 90 45
=> 28 90 90
=> 29 90 90
=> 30 90 90
=> 31 90 90
=> 32 400 400
=> 33 400 400
=> 34 90 90
=> 35 90 45
=> 36 90 90
=> 37 90 90
=> 38 90 90
=> 39 90 90`},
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
