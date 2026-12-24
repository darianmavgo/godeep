package content

import (
	"testing"
	"time"
)

func TestModalDialog(t *testing.T) {
	p := pressPage(t, `<button id=under style="position:absolute;left:0;top:0;width:400px;height:300px;z-index:9">under</button>
		<div style="overflow:hidden;width:10px;height:10px;transform:translate(5px)"><dialog id=d style="width:100px;height:40px;padding:0"><form method=dialog><input id=in><button id=ok value=yes>ok</button></form></dialog></div>
		<script>log=[];for(const e of ["beforetoggle","toggle","cancel","close"])d.addEventListener(e,(ev)=>log.push(e+(ev.newState||"")));under.onclick=()=>log.push("under")
		</script>`)
	d := p.Doc.ByID("d")
	if _, _, _, _, ok := p.Rect(d); ok {
		t.Error("it has a box before it is open")
	}
	eval(t, p, `d.showModal(); ""`)
	p.LayoutBox(400, nil)
	if x, y, w, h, _ := p.Rect(d); x != 147 || y != 127 || w != 106 || h != 46 {
		t.Errorf("it is at %v, %v, %v by %v, not in the middle of the window", x, y, w, h)
	}
	if n := p.HitTest(200, 165); n == nil || n.Tag != "form" {
		t.Errorf("the mouse meets %v in it", n)
	}
	if got := eval(t, p, `[d.matches(":modal"), d.open, document.activeElement.id, getComputedStyle(d).position, document.elementFromPoint(5,5).id].join()`); got != "true,true,in,fixed,d" {
		t.Error(got)
	}
	p.Click(5, 5, nil) // the backdrop keeps clicks from the page
	if next := p.nextFocusable(p.Doc.ByID("ok"), false); next == nil || next.Get("id") != "in" {
		t.Errorf("Tab leaves it for %v", next)
	}
	p.KeyInput(p.Doc.ByID("in"), KeyInputEvent{Key: "Escape"})
	if got := later(t, p); got != "" {
		t.Error(got)
	} else if got := eval(t, p, `log.join()+" "+d.open+d.matches(":modal")`); got != "beforetoggleopen,cancel,beforetoggleclosed,toggleclosed,close falsefalse" {
		t.Error(got)
	}
	eval(t, p, `d.showModal(); ""`)
	p.LayoutBox(400, nil)
	x, y, w, h, _ := p.Rect(p.Doc.ByID("ok"))
	p.Click(x+w/2, y+h/2, nil)
	if got := eval(t, p, `d.open+d.returnValue`); got != "falseyes" {
		t.Error("its form:", got)
	}
	if got := eval(t, p, `const r=[]; d.show(); r.push(d.matches(":modal")); try{d.showModal()}catch(e){r.push(e.name)} d.close("x"); r.push(d.returnValue); r.join()`); got != "false,InvalidStateError,x" {
		t.Error(got)
	}
}

func TestPopover(t *testing.T) {
	p := pressPage(t, `<button id=b popovertarget=m style="position:absolute;left:0;top:0;width:50px;height:20px">menu</button>
		<div id=m popover style="margin:0;left:60px;top:60px;right:auto;bottom:auto;width:100px;height:50px">menu<button id=sub popovertarget=n style="position:absolute;left:0;top:30px;width:50px;height:20px">more</button><div id=n popover style="margin:0;left:200px;top:60px;width:50px;height:50px">n</div></div>
		<div id=man popover=manual>stays</div><p id=other style="margin-top:200px">text</p>
		<script>log=[];m.addEventListener("toggle",(e)=>log.push(e.oldState+">"+e.newState));open=()=>[m,n,man].map(e=>+e.matches(":popover-open")).join("");</script>`)
	step := func(what, want string) {
		t.Helper()
		p.LayoutBox(400, nil)
		if got := eval(t, p, `open()`); got != want {
			t.Errorf("%s: %s are open, want %s", what, got, want)
		}
	}
	step("at first", "000")
	p.Click(10, 10, nil)
	step("its button", "100")
	later(t, p)
	if x, y, _, _, ok := p.Rect(p.Doc.ByID("m")); !ok || x != 60 || y != 60 {
		t.Errorf("it is at %v, %v (%v)", x, y, ok)
	}
	p.Click(70, 100, nil)
	step("a button in it", "110")
	p.Click(150, 70, nil)
	step("a click in the first", "100")
	p.Click(10, 10, nil)
	step("its button again", "000")
	eval(t, p, `m.showPopover(); man.showPopover(); ""`)
	step("by script", "101")
	p.Click(20, 280, nil)
	step("a click beside it", "001")
	eval(t, p, `m.showPopover(); ""`)
	p.KeyInput(nil, KeyInputEvent{Key: "Escape"})
	step("Escape", "001")
	if got := eval(t, p, `const r=[man.togglePopover(), man.togglePopover(true)]; try { other.showPopover() } catch (e) { r.push(e.name) } r.join()`); got != "false,true,NotSupportedError" {
		t.Error(got)
	}
	if got := later(t, p); got != "" {
		t.Error(got)
	} else if got := eval(t, p, `log[0]`); got != "closed>open" {
		t.Error(got)
	}
}

func TestCommandButton(t *testing.T) {
	p := pressPage(t, `<button id=b commandfor=d command=show-modal>o</button><dialog id=d><button id=c commandfor=d command=close value=v>x</button></dialog>`)
	if got := eval(t, p, `const r=[]; d.addEventListener("command",(e)=>r.push(e.command+e.source.id)); b.click(); r.push(d.matches(":modal")); c.click(); r.push(d.open, d.returnValue); r.join()`); got != "show-modalb,true,closec,false,v" {
		t.Error(got)
	}
}

// later lets the events come that a task of their own brings.
func later(t *testing.T, p *Page) string {
	t.Helper()
	eval(t, p, `came = false; setTimeout(() => came = true, 5); ""`)
	for range 400 {
		p.Tick()
		if eval(t, p, `came`) == "true" {
			return ""
		}
		time.Sleep(time.Millisecond)
	}
	return "the timer never came"
}
