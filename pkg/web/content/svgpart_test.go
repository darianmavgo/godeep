package content

import "testing"

// What is under the mouse in a drawing. The answers are Chromium's.
func TestSVGPart(t *testing.T) {
	p := loadHTML(t, `<body style="margin:0"><svg id=s width=200 height=200 viewBox="0 0 100 100" style="position:absolute;left:10px;top:20px">
<defs><circle id=dot r=5 /><clipPath id=half><rect width=60 height=100 /></clipPath></defs>
<g id=g transform="translate(10 10)" fill=none stroke=red stroke-width=4><rect id=r width=20 height=20 /></g>
<path id=p d="M50 10h20v20h-20z"/><use id=u href="#dot" x=85 y=20 />
<rect id=cut x=50 y=40 width=40 height=10 clip-path="url(#half)"/>
<rect id=off x=0 y=60 width=20 height=20 pointer-events=none /><rect id=all x=30 y=60 width=20 height=20 fill=none pointer-events=all />
<text id=t x=60 y=75 font-size=10>one <tspan id=ts>two</tspan></text>
<svg id=in x=0 y=85 width=10 height=10 viewBox="0 0 1 1"><rect id=c width=5 height=5 /></svg></svg>
<svg id=leaf width=50 height=50 style="position:absolute;left:300px;top:0;pointer-events:none"><path id=lp d="M0 0h20v20H0z" pointer-events=auto /></svg>
<script>var at=(x,y)=>{const e=document.elementFromPoint(10+2*x,20+2*y);return e.id||e.tagName}</script>`)
	defer p.Close()
	evals(t, p, [][2]string{
		{"[at(10,20),at(20,20),at(31,31),at(33,20)].join()", "r,s,r,s"},
		{"[at(60,20),at(85,22),at(81,16)].join()", "p,u,s"},
		{"[at(55,45),at(65,45)].join()", "cut,s"},
		{"[at(10,70),at(40,70)].join()", "s,all"},
		{"[at(62,72),at(82,72)].join()", "t,ts"},
		{"[at(5,90),at(11,90)].join()", "c,s"},
		{"var P=s.querySelector('#p'),V=v=>(P.setAttribute('visibility',v),at(60,20)+getComputedStyle(P).visibility);[V('hidden'),V('collapse'),V('visible')].join()", "shidden,scollapse,pvisible"},
		{"P.setAttribute('opacity',0);P.setAttribute('fill-opacity',0);[V('hidden'),V('collapse'),V('visible')].join()", "shidden,scollapse,pvisible"},
		{"P.setAttribute('pointer-events','all');V('hidden')", "phidden"},
		{"[document.elementFromPoint(305,5).id,document.elementFromPoint(330,30).tagName].join()", "lp,BODY"},
	})
}

// What scripts see of lengths, angles and lists. The answers are Chromium's.
func TestSVGValues(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body style="margin:0;font-size:10px"><svg id=s width=200 height=100 style="position:absolute;left:0;top:0;font-size:10px">
<rect id=r x="2em" y="1vw" width="calc(1em + 10px)" height="-5" /><filter id=f x=bad /><marker id=m orient="1turn"/><polyline id=po points="1,2 3,4 5"/><text id=t x="1 2 3">abc</text>
<g id=g transform="translate(1 2),"/><path id=pa d="M10 10H50V50" fill=none stroke-width=10 /><ellipse id=e cx=10 cy=10 rx=-5 ry=5 /></svg>
<div style="position:absolute;left:0;top:200px;width:100px;height:100px;transform:scale(2)"><svg id=big width=100 height=100></svg></div>
<script>var $=i=>document.getElementById(i),no=f=>{try{return f()+""}catch(e){return e.name}}</script>`)
	defer p.Close()
	evals(t, p, [][2]string{
		{"var x=$('r').x.baseVal;[x.unitType,x.value,x.valueInSpecifiedUnits].join()", "3,20,2"},
		{"var w=$('r').width.baseVal;[w.unitType,w.value,w.valueAsString].join()", "0,20,calc(1em + 10px)"},
		{"[$('r').y.baseVal.unitType,$('r').height.baseVal.valueAsString,$('f').x.baseVal.valueAsString].join()", "0,0,-10%"},
		{"no(()=>$('r').x.animVal.value=3)", "NoModificationAllowedError"},
		{"no(()=>$('m').orientAngle.baseVal.convertToSpecifiedUnits(5))", "NotSupportedError"},
		{"[$('m').orientAngle.baseVal.unitType,$('m').orientAngle.baseVal.value].join()", "0,360"},
		{"$('m').setOrientToAuto();[$('m').orientType.baseVal,$('m').getAttribute('orient')].join()", "1,auto"},
		{"[$('po').points.length,$('po').animatedPoints[1].y].join()", "2,4"},
		{"$('g').transform.baseVal.length", "0"},
		{"var l=$('t').x.baseVal,it=l[1];$('t').setAttribute('x','7');it.value=9;[l.length,$('t').getAttribute('x'),l[0]===l[0]].join()", "1,7,false"},
		{"[[45,15],[54,6],[54,55]].map(([x,y])=>$('pa').isPointInStroke({x,y})).join()", "true,true,false"},
		{"var b=$('e').getBBox();[b.x,b.y,b.width].join()", "5,5,10"},
		{"var q=$('big').getScreenCTM();[q.a,q.d,q.e,q.f].join()", "2,2,-50,150"},
	})
}
