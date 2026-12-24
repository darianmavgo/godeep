package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/key"
)

// "Use another account" in Google's list slides the list out and the form in.
// Until the transition has ended the page is dimmed, both are in it and the
// form can't be typed into. Frames come only when the window asks for them.
func TestFormThatSlidesIn(t *testing.T) {
	waitLikeTheWindow(t)
	page := writeHTML(t, "slide.html", `<!doctype html><title>x</title><style>
		body { margin: 0 } button, input { display: block; width: 300px; height: 40px; margin: 20px }
		#box { width: 600px; height: 300px; white-space: nowrap }
		.view { display: inline-block; width: 600px; vertical-align: top }
		.start .view { transform: translateZ(0) } .end .view { transform: translate3d(-100%, 0, 0) }
		.moves { overflow-x: hidden } .moves .view { transition: transform .3s cubic-bezier(.4, 0, .2, 1) }
		.busy { opacity: .4; pointer-events: none }</style>
		<div id=box><div class=view id=list><button id=other>Use another account</button></div></div>
		<script>other.onclick = () => setTimeout(() => {
			box.classList.add("start", "busy");
			const form = document.createElement("div");
			form.className = "view";
			form.innerHTML = "<input id=email type=email disabled>";
			box.append(form);
			requestAnimationFrame(() => {
				box.offsetWidth;
				box.classList.add("moves");
				box.addEventListener("transitionend", function done() {
					box.removeEventListener("transitionend", done);
					list.remove();
					box.className = "";
					email.disabled = false;
					email.focus();
				});
				box.classList.replace("start", "end");
			});
		}, 30)</script>`)
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	run := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			r.now = time.Now()
			r.ops.Reset()
			w.webView(r.gtx())
			r.router.Frame(&r.ops)
			wait := time.Until(end)
			if at, ok := r.router.WakeupTime(); ok {
				wait = min(wait, time.Until(at))
			}
			select {
			case <-w.wake:
			case <-time.After(max(wait, 5*time.Millisecond)):
			}
		}
	}
	run(200 * time.Millisecond)
	b := findBoxForNode(w.web.box, w.web.page.Doc.ByID("other"))
	if b == nil {
		t.Fatal("no box for the button")
	}
	x, y := boxCenter(b)
	r.click(float32(x), float32(y))
	for end := time.Now().Add(10 * time.Second); !w.web.typing() && time.Now().Before(end); {
		run(100 * time.Millisecond)
	}
	r.router.Queue(key.EditEvent{Text: "a"})
	run(300 * time.Millisecond)
	w.takeBack(-1)
	doc := w.web.page.Doc
	if doc.ByID("list") != nil {
		t.Error("the list is still there")
	}
	if email := doc.ByID("email"); email == nil || email.Get("value") != "a" {
		t.Error("the form can't be typed into")
	}
	if got := doc.ByID("box").Get("class"); got != "" {
		t.Errorf("the page is still %q", got)
	}
}
