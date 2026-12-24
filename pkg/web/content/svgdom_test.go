package content

import "testing"

// The answers are Chrome's.
func TestSVGForScripts(t *testing.T) {
	p := loadHTML(t, `<body style="margin:0"><svg id=s class="a b" width="400" height="300" viewBox="0 0 200 100" style="position:absolute;left:10px;top:20px"><g id=g transform="translate(10 20) rotate(90)"><rect id=r x="1" y="2" width="50%" height="2em" transform="scale(2)" font-size="10"/></g><path id=p d="M0 0L30 40h10v-10C50 30 60 40 70 30a5 5 0 0 1 10 0q5 5 10 0t10 0z" transform="matrix(1 2 3 4 5 6) skewX(45)"/><polygon id=po points="0,0 10,0 10,10"/><line id=l x1=0 y1=0 x2=3 y2=4 /><ellipse id=e rx=3 ry=5 /><circle id=k r=7 /><rect id=rr width=10 height=20 rx=2 /><use id=u href="#p"/><marker id=m orient=45 markerUnits="userSpaceOnUse"/><linearGradient id=lg spreadMethod=reflect gradientTransform="rotate(5)"/><text id=t x="1 2" textLength=5>hey</text><svg id=in x=5 y=5 width=50 height=50 viewBox="0 0 10 10" preserveAspectRatio="xMinYMax slice"><circle id=c r=2 /></svg></svg>
<script>var $=i=>document.getElementById(i),n=v=>+(+v).toFixed(3)+"",m=x=>x?[x.a,x.b,x.c,x.d,x.e,x.f].map(n).join(' '):x,q=p=>n(p.x)+','+n(p.y)</script>`)
	defer p.Close()
	evals(t, p, [][2]string{
		{"$('s').className+($('s').className===$('s').className)+$('s').className.baseVal", "[object SVGAnimatedString]truea b"},
		{"m($('r').getCTM())", "0 4 -4 0 20 90"},
		{"m($('g').getCTM())", "0 2 -2 0 20 90"},
		{"m($('s').getCTM())", "2 0 0 2 0 50"},
		{"m($('c').getCTM())", "5 0 0 5 5 5"},
		{"m($('in').getCTM())", "10 0 0 10 10 60"},
		{"m($('c').getScreenCTM())", "10 0 0 10 20 80"},
		{"m($('s').getScreenCTM())", "2 0 0 2 10 70"},
		{"n($('r').width.baseVal.value)", "100"},
		{"n($('r').height.baseVal.value)", "20"},
		{"$('r').height.baseVal.unitType+$('r').height.baseVal.valueAsString+$('r').height.baseVal.valueInSpecifiedUnits", "32em2"},
		{"$('r').width.baseVal.value=20,$('r').getAttribute('width')", "10%"},
		{"$('r').width.baseVal.valueAsString='3px',$('r').getAttribute('width')", "3px"},
		{"$('r').transform.baseVal[0].type+m($('r').transform.baseVal.getItem(0).matrix)", "32 0 0 2 0 0"},
		{"$('g').transform.baseVal[1].type+' '+$('g').transform.baseVal[1].angle", "4 90"},
		{"m($('p').transform.baseVal.consolidate().matrix)", "1 2 4 6 5 6"},
		{"var tr=$('s').createSVGTransform();tr.setTranslate(3,4);$('r').transform.baseVal.appendItem(tr);$('r').getAttribute('transform')", "scale(2 2) translate(3 4)"},
		{"$('r').transform.baseVal.getItem(0).setRotate(30,1,2),$('r').getAttribute('transform')", "rotate(30 1 2) translate(3 4)"},
		{"$('r').transform.baseVal.clear(),JSON.stringify($('r').getAttribute('transform'))", "null"},
		{"$('p').getTotalLength().toFixed(1)", "244.9"},
		{"q($('p').getPointAtLength(60))", "40,40"},
		{"(e=>e.x.toFixed(2)+','+e.y.toFixed(2))($('p').getPointAtLength(110))", "75.31,25.01"},
		{"['po','l','e','rr'].map(i=>n($(i).getTotalLength())).join()", "34.142,5,24.883,55.314"},
		{"$('k').getTotalLength().toFixed(1)", "43.7"},
		{"q($('rr').getPointAtLength(0))", "2,0"},
		{"$('po').points.length+' '+$('po').points[1].x+' '+$('po').points", "3 10 [object SVGPointList]"},
		{"var pt=$('s').createSVGPoint();pt.x=7;pt.y=8;$('po').points.appendItem(pt);$('po').getAttribute('points')", "0 0 10 0 10 10 7 8"},
		{"$('u').href.baseVal+$('u').x.baseVal.value", "#p0"},
		{"$('m').orientAngle.baseVal.value+' '+$('m').orientType.baseVal+' '+$('m').markerUnits.baseVal+' '+$('m').markerWidth.baseVal.value", "45 2 1 3"},
		{"$('lg').spreadMethod.baseVal+' '+$('lg').gradientUnits.baseVal+' '+$('lg').gradientTransform.baseVal.length+' '+$('lg').x2.baseVal.valueAsString", "2 2 1 100%"},
		{"$('t').x.baseVal.length+' '+$('t').x.baseVal[1].value+' '+$('t').textLength.baseVal.value+' '+$('t').lengthAdjust.baseVal+' '+$('t').getNumberOfChars()", "2 2 5 1 3"},
		{"$('in').preserveAspectRatio.baseVal.align+' '+$('in').preserveAspectRatio.baseVal.meetOrSlice", "8 2"},
		{"m($('s').createSVGMatrix().translate(1,2).scale(3).rotate(90))", "0 3 -3 0 1 2"},
		{"SVGLength.SVG_LENGTHTYPE_PX+' '+SVGTransform.SVG_TRANSFORM_ROTATE+' '+SVGPreserveAspectRatio.SVG_MEETORSLICE_SLICE", "5 4 2"},
		{"[SVGPathElement,SVGTextElement,SVGGeometryElement,SVGTextPositioningElement].map(c=>Object.getPrototypeOf(c).name).join(' ')", "SVGGeometryElement SVGTextPositioningElement SVGGraphicsElement SVGTextContentElement"},
		{"$('rr').isPointInFill({x:1,y:1})+' '+$('rr').isPointInFill({x:0.1,y:.1})+' '+$('rr').isPointInStroke({x:0,y:5})", "true false true"},
		{"$('g').nearestViewportElement.id+' '+$('in').farthestViewportElement.id+' '+$('s').ownerSVGElement", "s s null"},
		{"$('in').viewBox.baseVal.width=20,$('in').getAttribute('viewBox')", "0 0 20 10"},
		{`["M40 30C50 30 60 40 70 30","M70 30a5 5 0 0 1 10 0","M80 30q5 5 10 0","M80 30q5 5 10 0t10 0","M0 0C100 0 100 100 0 100","M0 0q50 100 100 0","M0 0a50 30 20 1 1 40 40","M0 0A9 9 0 0 0 9 9"].map(d=>{var e=document.createElementNS('http://www.w3.org/2000/svg','path');e.setAttribute('d',d);$('s').append(e);var b=e.getBBox(),l=e.getTotalLength();e.remove();return l.toFixed(1)+' '+[b.x,b.y,b.width,b.height].map(n)}).join('|')`,
			"31.8 40,30,30,4.444|15.7 70,25,10,5|11.5 80,30,10,2.5|23.0 80,27.5,20,5|200.0 0,0,75,100|147.9 0,0,100,50|195.3 0,-21.92,96.181,65.944|14.1 0,0,9,9"},
		{"(e=>[e.color,e.fontSize,e.opacity,e.visibility].join('|'))(($('rr').outerHTML='<rect id=rr color=blue opacity=.5 font-size=10 visibility=hidden />',getComputedStyle($('rr'))))", "rgb(0, 0, 255)|10px|0.5|hidden"},
		{"(()=>{try{new SVGLength}catch(e){return e+''}})()", "TypeError: Failed to construct 'SVGLength': Illegal constructor"},
	})
}
