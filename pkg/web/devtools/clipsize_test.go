package devtools

import "testing"

// TestClippedSizes: overflow: clip doesn't scroll, so what has it is no smaller than its
// content in a flex box or a grid, unlike with overflow: hidden. Pictures have it from the browser.
func TestClippedSizes(t *testing.T) {
	const page = `<!doctype html><title>t</title><style>
body { margin: 0; width: 300px }
p { margin: 0; width: 90px; height: 40px }
.row { display: flex; width: 50px }
.col { display: flex; flex-direction: column; height: 50px; width: 200px }
.grid { display: grid; width: 50px; grid-template-columns: 1fr 1fr }
.is { width: 20px; aspect-ratio: 1 }
.clip { overflow: clip }
.hidden { overflow: hidden }
canvas { width: 40px; height: 40px }
</style>
<div class=row><div class=clip><p></div><div class=hidden><p></div><canvas></canvas><canvas></canvas></div>
<div class=col><div class=clip><p></div><div class=hidden><p></div></div>
<div class=grid><div class=clip><p></div><div class=hidden><p></div><canvas></canvas></div>
<div class="is clip"><p></div><div class="is hidden"><p></div>`
	stylesLike(t, "clipsize", map[string]string{"/": page},
		"run document.title = [...document.querySelectorAll('.clip, .hidden, canvas')].map((e) => { const r = e.getBoundingClientRect(); return e.className + ' ' + r.width + 'x' + r.height }).join(' | ')",
		`DOM.getOuterHTML {"nodeId":"$title"}`)
}
