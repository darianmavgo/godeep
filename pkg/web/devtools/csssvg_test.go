package devtools

import "testing"

// The attributes of drawings that are declarations, and shorthands with variables.
func TestStylesOfDrawings(t *testing.T) {
	const page = `<!doctype html><html lang=en><head><style>
:root { --a: 2px; --t: .2s }
#a { transition: opacity var(--t) ease-in, color 1s; margin: 0 var(--a); border: var(--a) solid transparent; background: red var(--b) }
#b { border: 1px solid var(--c); padding: 1px 2px var(--a) 3px; flex: 1 var(--a); font: bold var(--a) serif; border-bottom: none }
#c { transition: var(--t); border-radius: 3px var(--a); inset: calc(1px + var(--a)) 2px; overflow: hidden var(--o); margin: 1px var(--a) !important }
#c[title=x i] , [dir='ltr']#c { border-bottom: none !important }
</style></head><body><p id=a>x</p><p id=b>x</p><p id=c title=X dir=ltr>x</p><p id=l lang=fr>x</p>
<ul><li id=e>x</li></ul><label style="display:flex"><input id=k type=checkbox style="position:absolute"><b id=f>x</b></label><div style="display:none"><p style="display:flex"><b id=h>x</b></p></div>
<svg id=s width=18 height="50%" viewBox="0 0 9 9" fill=red stroke="#123456" overflow=visible x=3 lang=de transform="scale(2)" preserveAspectRatio=none>
<path id=p d="M9 1 a2 2 0 0 1 3 4h5L 2,3z" fill="#464646" stroke-width=2 stroke-linecap=round opacity=.5 fill-rule=evenodd class=k transform="translate(1 2)" stroke-dasharray="1 2" color=blue display=inline visibility=visible />
<rect id=r x=1 y=2 width=3 height="4px" rx=1 ry=2% fill=currentColor pointer-events=none clip-path="url(#k)" mask=none style="fill:blue" />
<circle id=i cx=1 cy=2em r=3 stroke-opacity=.5 stroke-miterlimit=3 cursor=pointer stop-color=red vector-effect=non-scaling-stroke fill=none />
<text id=t x=1 y=2 font-size=9 font-family="a b" font-weight=700 text-anchor=middle dominant-baseline=middle letter-spacing=1 dx=3 fill=wrong><tspan id=u x=3>x</tspan></text>
<path id=w style="d:path('m1 1v2h3z')" /><svg id=n width=5 height=6 x=1 y=2></svg><title id=o>x</title><g id=g transform="rotate(45 1 2)" fill="none" stroke="rgb(1,2,3)" opacity=1></g>
<image id=m width=3 height=4 x=5 href="data:,"/><use id=q href="#p" x=1 y=2 width=3 height=4 /></svg></body></html>`
	steps := []string{`CSS.enable`}
	for _, id := range []string{"a", "b", "c", "l", "s", "p", "r", "i", "t", "u", "n", "g", "m", "q"} {
		steps = append(steps, `CSS.getMatchedStylesForNode {"nodeId":"$#`+id+`"}`)
	}
	steps = append(steps, `Runtime.evaluate {"returnByValue":true,"expression":"[...document.querySelectorAll('[id]')].map(e => { const s = getComputedStyle(e); return e.id + ' ' + ['transition','-webkit-locale','d','min-width','overflow-clip-margin','text-align','display','width'].map(p => s.getPropertyValue(p)).join(' ; ') })"}`)
	stylesLike(t, "drawings", map[string]string{"/": page}, steps...)
}
