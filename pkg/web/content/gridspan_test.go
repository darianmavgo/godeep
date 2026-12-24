package content

import (
	"fmt"
	"strings"
	"testing"
)

// How large the columns and rows of a grid are when items are in several of
// them, as Chrome says it.
func TestGridSpans(t *testing.T) {
	for _, c := range [][2]string{
		{`<!doctype html><style>body{margin:0;width:900px}.g{display:grid;align-content:start;justify-content:start;align-items:start;justify-items:start}i{display:inline-block;height:10px;vertical-align:top}</style><div id=h></div><pre id=o></pre><script>
// template, gap, items start/span:width[+width], where + may break the line; a width of the grid
const C=[['auto auto auto',12,'1/1:287 3/1:287 1/2:383 2/2:383 1/3:684'],['auto auto auto',0,'1/1:100 1/2:300'],['auto auto auto',0,'1/1:100 2/1:50 1/2:300'],['auto auto',10,'1/2:200'],
['100px auto',0,'1/2:300'],['100px auto auto',5,'2/1:40 1/3:300'],['minmax(50px,auto) auto',0,'1/2:200'],['minmax(auto,60px) auto',0,'1/2:200'],['minmax(auto,60px) minmax(auto,80px)',0,'1/2:200'],
['minmax(10px,60px) auto',0,'1/2:200'],['min-content max-content',0,'1/2:100+100'],['min-content auto',0,'1/2:100+100+50'],['min-content auto',0,'1/1:30+30 1/2:100+100+50'],['max-content max-content',0,'1/1:20 1/2:100+100'],['auto auto',0,'1/2:100+100',150],
['auto auto',0,'1/1:30 1/2:100+100',150],['auto auto auto',0,'2/1:60+60 1/3:90+90+90',200],['auto auto auto',0,'2/1:60+60 1/2:90+90 2/2:120+20',200],['1fr auto',0,'1/2:200 2/1:40',400],['1fr auto',0,'1/2:300 2/1:40',200],
['fit-content(80px) auto',0,'1/2:100+100+50'],['fit-content(80px) fit-content(120px)',0,'1/2:100+100+50'],['fit-content(80px) auto',0,'1/1:30+30+30 2/1:20 1/2:100+100+50'],['minmax(min-content,100px) auto',0,'1/2:80+80'],['minmax(20px,min-content) auto',0,'1/2:80+80'],['minmax(20px,max-content) auto auto',4,'3/1:33 1/2:80+80 2/2:90+20 1/3:400'],
['auto min-content max-content auto',2,'1/1:10+10 2/1:20+30 3/1:15+15 4/1:9 1/2:70+20 2/2:80+30 3/2:60+60 1/3:200+40 1/4:300+60'],['auto auto auto auto',2,'1/1:10+10 1/2:70+20 2/2:80+30 3/2:60+60 1/3:200+40 1/4:300+60',340],['0 auto 0 auto',2,'1/3:200+40 2/2:50 3/2:90'],['auto 50px auto',3,'1/3:200 1/2:80 3/1:40'],
['minmax(0,1fr) auto auto',0,'1/3:300 2/2:100 2/1:30',500],['repeat(4,auto)',6,'1/2:99 3/2:99 2/2:160 1/4:500'],['repeat(4,minmax(30px,auto))',6,'1/2:99 3/2:20 2/2:160'],['minmax(auto,max-content) minmax(min-content,auto)',0,'1/2:60+60+60 1/1:40+10'],['minmax(auto,60px) auto',0,'1/1:100 2/1:30'],['minmax(auto,60px) auto',0,'1/1:70+70 1/2:90+90'],['fit-content(60px) auto',0,'1/1:100 2/1:30']];
const R=[];for(const [t,g,it,w] of C){const d=document.createElement('div');d.className='g';d.style.gap=g+'px';d.style.gridTemplateColumns=t;if(w)d.style.width=w+'px';else d.style.width='max-content';
for(const x of it.split(' ')){const [p,ws]=x.split(':'),[s,n]=p.split('/');const e=document.createElement('div');e.style.gridColumn=s+' / span '+n;for(const v of ws.split('+')){const i=document.createElement('i');i.style.width=v+'px';e.append(i,document.createElement('wbr'))}d.append(e)}
h.append(d);R.push(getComputedStyle(d).gridTemplateColumns);
const v=document.createElement('div');v.className='g';v.style.gap=g+'px';v.style.gridTemplateRows=t;v.style.width='500px';for(const x of it.split(' ')){const [p,ws]=x.split(':'),[s,n]=p.split('/');const e=document.createElement('div');e.style.gridRow=s+' / span '+n;e.style.height=ws.split('+').reduce((a,b)=>+a+ +b)+'px';e.style.width='5px';v.append(e)}h.append(v);R.push('   rows '+getComputedStyle(v).gridTemplateRows)}
h.style.display='none';o.textContent=R.map(x=>'=> '+x.replace(/[\d.]+px/g,m=>Math.round(parseFloat(m)*10)/10)).join('\n')</script>`, `=> 287.7 84.7 287.7
=>    rows 287.7 84.7 287.7
=> 100 200 0
=>    rows 100 200 0
=> 175 125 0
=>    rows 175 125 0
=> 95 95
=>    rows 95 95
=> 100 200
=>    rows 100 200
=> 100 40 150
=>    rows 100 40 150
=> 50 150
=>    rows 50 150
=> 60 140
=>    rows 60 140
=> 60 80
=>    rows 90 110
=> 60 190
=>    rows 60 190
=> 50 150
=>    rows 100 100
=> 50 200
=>    rows 125 125
=> 30 220
=>    rows 60 190
=> 20 180
=>    rows 20 180
=> 75 75
=>    rows 100 100
=> 30 120
=>    rows 30 170
=> 46.7 106.7 46.7
=>    rows 75 120 75
=> 50 120 30
=>    rows 60 120 20
=> 360 40
=>    rows 160 40
=> 160 40
=>    rows 260 40
=> 80 170
=>    rows 125 125
=> 80 120
=>    rows 125 125
=> 80 170
=>    rows 160 90
=> 100 60
=>    rows 100 80
=> 20 140
=>    rows 20 140
=> 60 217.5 154.5
=>    rows 20 237.5 134.5
=> 61.7 51.7 212.2 28.4
=>    rows 70.9 105.9 111.4 65.9
=> 59 107 103 65
=>    rows 64.4 112.4 103.4 73.8
=> 0 236 0 88
=>    rows 0 236 0 88
=> 65.5 50 78.5
=>    rows 65.5 50 78.5
=> 400 30 70
=>    rows 200 30 70
=> 105.3 135.8 135.8 105.3
=>    rows 105.3 135.8 135.8 105.3
=> 46.5 77 77 30
=>    rows 46.5 77 77 30
=> 50 130
=>    rows 50 130
=> 60 30
=>    rows 100 30
=> 60 120
=>    rows 140 40
=> 100 30
=>    rows 100 30`},
		{`<!doctype html><style>.g{display:grid;width:300px;align-content:start}</style><div id=h></div><pre id=o></pre><script>
const C=[['minmax(auto,60px) auto','1/1:100 2/1:30'],['minmax(auto,60px) minmax(auto,80px)','1/2:200'],['minmax(auto,60px) minmax(auto,80px)','1/2:200o'],['minmax(auto,60px)','1/1:100o'],['fit-content(60px) auto','1/1:100 2/1:30 1/2:250'],['fit-content(60px)','1/1:100o'],['auto auto','1/1:90o 1/2:200']];
o.textContent=C.map(([t,it])=>{const v=document.createElement('div');v.className='g';v.style.gridTemplateRows=t;for(const x of it.split(' ')){const [p,q]=x.split(':'),[s,n]=p.split('/');const e=document.createElement('div');e.style.gridRow=s+' / span '+n;if(q.endsWith('o'))e.style.overflow='hidden';e.innerHTML='<div style="height:'+parseInt(q)+'px">';v.append(e)}h.append(v);return '=> '+getComputedStyle(v).gridTemplateRows}).join('\n')</script>`, `=> 60px 30px
=> 60px 80px
=> 60px 80px
=> 60px
=> 160px 90px
=> 60px
=> 90px 110px`},
		{`<!doctype html><style>.g{display:grid;width:300px}</style><div id=h></div><pre id=o></pre><script>
const C=[['1fr 1fr','1/1:300o',200],['1fr 1fr','1/1:300',200],['auto 1fr','1/1:300o 2/1:20',200],['auto auto','1/1:300o 2/1:50',200],['auto auto','1/1:300o 2/1:50',0],['fit-content(60px) 1fr','1/1:100o 2/1:20',0],['minmax(auto,1fr) 40px','1/1:300o',200],['1fr','1/1:300o',0],['min-content 1fr','1/1:300o 2/1:9',200],['1fr 1fr','1/2:500o',200],['auto auto','1/2:500o 1/1:30',200],['1fr 1fr','1/1:300op',200]];
o.textContent=C.map(([t,it,H])=>{const v=document.createElement('div');v.className='g';if(H)v.style.height=H+'px';v.style.gridTemplateRows=t;for(const x of it.split(' ')){const [p,q]=x.split(':'),[s,n]=p.split('/');const e=document.createElement('div');e.style.gridRow=s+' / span '+n;if(q.includes('o'))e.style.overflow='hidden';if(q.includes('p'))e.style.cssText+='padding:60px 0;border:5px solid';e.innerHTML='<div style="height:'+parseInt(q)+'px">';v.append(e)}h.append(v);return '=> '+getComputedStyle(v).gridTemplateRows}).join('\n')</script>`, `=> 100px 100px
=> 300px 0px
=> 180px 20px
=> 150px 50px
=> 300px 50px
=> 60px 20px
=> 160px 40px
=> 300px
=> 300px 9px
=> 100px 100px
=> 30px 170px
=> 130px 70px`},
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
				t.Errorf("grid %d: got %q, want %q", i, got[min(i, len(got)-1)], want)
			}
		}
		p.Close()
	}
}
