package devtools

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// Input: the mouse and the keyboard, as a client wants them (Chromium's
// content/browser/devtools/protocol/input_handler.cc). Fingers are in touch.go, dragging in
// drag.go.

func init() { Register("Input", newInput) }

// Hands is what a Target has too if it is a window: that knows what has the focus,
// and goes where a click leads. Without it the session does both.
type Hands interface {
	// Act has fn give the page an event, on the goroutine that has the page, does
	// what the result asks for as if the user had done it with those keys held,
	// and then calls done, also if there is no page (any more).
	Act(held content.Held, fn func(p *content.Page, focused *dom.Node) content.ClickResult, done func())
	// IgnoreInput has the window drop what the user does to the page, or no longer.
	IgnoreInput(ignore bool)
}

type input struct {
	s        *Session
	focused  *dom.Node // without Hands
	script   *dom.Node // what FocusedByScript last said
	ignoring bool
	fingers  map[int]content.Finger // that are down, where they are in the window
	touches  []waitingTouch         // that wait for a frame

	intercepts, took bool // drags; and the page knows
}

func newInput(s *Session) Part {
	in := &input{s: s}
	return Part{
		Commands: Commands{
			"dispatchMouseEvent": in.mouse,
			"dispatchKeyEvent":   in.key,
			"insertText":         in.insert,
			"imeSetComposition":  in.compose,
			"dispatchTouchEvent": in.touch,
			"dispatchDragEvent":  in.drag,
			"setInterceptDrags":  in.intercept,
			"cancelDragging":     in.giveUp,

			"synthesizeTapGesture":       in.tap,
			"synthesizeScrollGesture":    in.scroll,
			"synthesizePinchGesture":     in.pinch,
			"emulateTouchFromMouseEvent": in.fromMouse,

			"setIgnoreInputEvents": in.ignore,
		},
		Page: func(p *content.Page) {
			in.focused, in.script, in.fingers, in.took = nil, nil, nil, false
			in.leaveTouches()
			in.taker(p)
		},
		Close: func() {
			in.leaveTouches()
			in.drop(false)
			if in.intercepts = false; in.took {
				in.taker(in.s.page)
			}
		},
	}
}

func (in *input) ignore(c *Call) (any, error) {
	var a struct {
		Ignore bool `json:"ignore"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	in.drop(a.Ignore)
	return nil, nil
}

func (in *input) drop(ignore bool) {
	if h, ok := in.s.target.(Hands); ok && in.ignoring != ignore {
		h.IgnoreInput(ignore)
	}
	in.ignoring = ignore
}

// act has fn give the page an event, and answers c once that is done.
func (in *input) act(c *Call, held content.Held, fn func(p *content.Page, focused *dom.Node) content.ClickResult) (any, error) {
	if c.Page == nil {
		return nil, &Error{Code: -32603, Message: "Internal error"}
	}
	if _, ok := in.s.target.(Hands); ok {
		answer := c.Later()
		in.send(c.Page, held, fn, func() { answer(nil, nil) })
		return nil, nil
	}
	in.send(c.Page, held, fn, func() {})
	return nil, nil
}

// send has fn give p an event, and calls done once that is over.
func (in *input) send(p *content.Page, held content.Held, fn func(p *content.Page, focused *dom.Node) content.ClickResult, done func()) {
	if h, ok := in.s.target.(Hands); ok {
		h.Act(held, fn, done)
		return
	}
	in.follow(p)
	res := fn(p, in.focused)
	if res.Blur {
		in.focused = nil
	} else if res.Focus != nil {
		in.focused = res.Focus
	}
	in.follow(p)
	if res.ScrollTo != nil {
		_, _, x, _ := p.Viewport()
		p.ScrollTo(x, *res.ScrollTo)
	}
	if res.Navigate != "" && p.Leads(res.Navigate) && held.OpensElsewhere(false) != "" {
		p.OpenApart(res)
	} else if res.Navigate != "" && p.Leads(res.Navigate) {
		in.s.target.Navigate(res.Navigate)
	}
	done()
}

// follow takes the focus to where a script has put it.
func (in *input) follow(p *content.Page) {
	if n := p.FocusedByScript(); n != in.script {
		in.script, in.focused = n, n
	}
}

// timeOf is what a client gives as the seconds since 1970, or the zero time for none.
func timeOf(seconds *float64) time.Time {
	if seconds == nil {
		return time.Time{}
	}
	return time.UnixMicro(int64(*seconds * 1e6))
}

func heldOf(modifiers int) content.Held {
	return content.Held{Alt: modifiers&1 != 0, Ctrl: modifiers&2 != 0, Meta: modifiers&4 != 0, Shift: modifiers&8 != 0}
}

func invalid(format string, a ...any) error {
	return &Error{Code: invalidParams, Message: fmt.Sprintf(format, a...)}
}

func float32s(l ...float64) bool {
	for _, v := range l {
		if math.IsNaN(v) || math.Abs(v) > math.MaxFloat32 {
			return false
		}
	}
	return true
}

type pointerProps struct {
	Force      float64 `json:"force"`
	Tangential float64 `json:"tangentialPressure"`
	TiltX      float64 `json:"tiltX"`
	TiltY      float64 `json:"tiltY"`
	Twist      int     `json:"twist"`
}

func (p pointerProps) check() error {
	switch {
	case p.Force < 0 || p.Force > 1:
		return invalid("'force' should be in the range of [0,1]")
	case p.Tangential < -1 || p.Tangential > 1:
		return invalid("'tangential_pressure' should be in the range of [-1,1]")
	case p.TiltX < -90 || p.TiltX > 90:
		return invalid("'tilt_x' should be in the range of [-90,90]")
	case p.TiltY < -90 || p.TiltY > 90:
		return invalid("'tilt_y' should be in the range of [-90,90]")
	case p.Twist < 0 || p.Twist > 359:
		return invalid("'twist' should be in the range of [0,359]")
	}
	return nil
}

// need says which of the parameters that a command must have is missing.
func need(c *Call, names ...string) error {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(c.Params, &m)
	for _, name := range names {
		if _, ok := m[name]; !ok {
			return &Error{Code: invalidParams, Message: "Invalid parameters", Data: undone(c.Params, name, isMissing, 0)}
		}
	}
	return nil
}

func (in *input) mouse(c *Call) (any, error) { return in.mouseAs(c, "") }

// mouseAs is the mouse, or what scripts take for a pointer of that type.
func (in *input) mouseAs(c *Call, pointer string) (any, error) {
	var a struct {
		Type       string
		X, Y       float64
		Modifiers  int
		Button     string
		Buttons    int // that are down
		DeltaX     *float64
		DeltaY     *float64
		ClickCount int
		Timestamp  *float64
		pointerProps
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "type", "x", "y"); err != nil {
		return nil, err
	}
	switch a.Type {
	case "mousePressed", "mouseReleased", "mouseMoved", "mouseWheel":
	default:
		return nil, invalid("Unexpected event type '%s'", a.Type)
	}
	switch a.Button {
	case "", "none", "left", "middle", "right", "back", "forward":
	default:
		return nil, invalid("Invalid mouse button")
	}
	if !float32s(a.X, a.Y) {
		return nil, invalid("Invalid coordinates")
	}
	happened := timeOf(a.Timestamp)
	if a.Type == "mouseWheel" {
		if a.DeltaX == nil || a.DeltaY == nil {
			return nil, invalid("'deltaX' and 'deltaY' are expected for mouseWheel event")
		}
		if !float32s(*a.DeltaX, *a.DeltaY) {
			return nil, invalid("Wheel deltas exceed the supported range")
		}
	} else if err := a.check(); err != nil {
		return nil, err
	}
	held := heldOf(a.Modifiers)
	other := map[string]int{"middle": content.MiddleButton, "right": content.RightButton}[a.Button]
	opens := held // where a link opens
	if a.Type == "mouseReleased" && a.Button == "middle" {
		opens.Ctrl, opens.Meta = true, true
	}
	if a.Type == "mouseReleased" && (a.Button == "back" || a.Button == "forward") {
		if h, ok := in.s.target.(Historian); ok {
			answer := c.Later()
			steps(h, map[string]int{"back": -1, "forward": 1}[a.Button], func() { answer(nil, nil) })
			return nil, nil
		}
	}
	return in.act(c, opens, func(p *content.Page, focused *dom.Node) (res content.ClickResult) {
		p.Happens(happened)
		defer p.Happens(time.Time{})
		if s := p.DeviceScale(); in.others(func(o *Overlay) bool { return o.takes(a.Type, a.Button, a.X/s, a.Y/s, held) }) {
			return res
		}
		x, y := pointOnPage(p, a.X, a.Y)
		p.Held, p.PointerType = held, pointer
		p.Held.Still = a.Type != "mouseMoved" && a.Type != "mouseWheel"
		if p.Held.Again = a.Type == "mouseMoved"; p.Held.Again {
			p.Held.Buttons = a.Buttons | map[string]int{"left": 1, "right": 2, "middle": 4, "back": 8, "forward": 16}[a.Button]
		}
		defer func() { p.PointerType, p.Held.Still, p.Held.Again, p.Held.Buttons = "", false, false, 0 }()
		// What is shown over the page hears of the mouse first, as that of a person.
		over := in.s.Overlay()
		if a.Type == "mouseMoved" && over.MouseMove(a.X, a.Y, held) ||
			a.Type == "mousePressed" && over.MouseDown(a.X, a.Y, held) ||
			a.Type == "mouseReleased" && over.MouseUp(a.X, a.Y) {
			return res
		}
		switch a.Type {
		case "mouseMoved":
			res.Changed = p.MouseMove(x, y)
		case "mouseWheel":
			if pointer != "" { // Chromium takes these the other way round
				return wheel(p, x, y, -*a.DeltaX, -*a.DeltaY)
			}
			return wheel(p, x, y, *a.DeltaX, *a.DeltaY)
		case "mousePressed":
			if a.Button == "left" {
				p.Extend, p.NewTab = held.Shift, held.Shift || held.Ctrl
				p.Clicks = a.ClickCount
				return p.Press(x, y, focused)
			} else if other != 0 {
				return p.PressOther(x, y, other, focused)
			}
		case "mouseReleased":
			if a.Button == "left" {
				p.NewTab = held.Shift || held.Ctrl
				return p.Release(x, y, focused)
			} else if other != 0 {
				return p.ReleaseOther(x, y, other, focused)
			}
		}
		return res
	})
}

// others gives what the clients draw over the page to fn, until it returns true. All of them
// hear of the input of any, as of a person's: one that has the person choose an element may
// not be the one that moves the mouse.
func (in *input) others(fn func(*Overlay) bool) bool {
	l := []*Session{in.s.Shown()}
	if h := in.s.shared.Load(); h != nil {
		l = append(l, h.sessions...)
	}
	for i, s := range l {
		if o := s.overlay; o != nil && o.Shows() && !slices.Contains(l[:i], s) && fn(o) {
			return true
		}
	}
	return false
}

// takes gives o the mouse before the page, and reports whether o took it.
func (o *Overlay) takes(typ, button string, x, y float64, held content.Held) bool {
	switch {
	case typ == "mouseMoved":
		return o.MouseMove(x, y, held)
	case typ == "mousePressed" && button == "left":
		return o.MouseDown(x, y, held)
	case typ == "mouseReleased" && button == "left":
		return o.MouseUp(x, y)
	}
	return false
}

// wheel turns the wheel at a point of the document, which scrolls what is there
// unless a script keeps it from that.
func wheel(p *content.Page, x, y, dx, dy float64) content.ClickResult {
	res := p.WheelEvent(x, y, dx, dy, false)
	if !res.Default {
		return res
	}
	res.Changed = true
	if _, took := p.Wheel(x, y, dx, dy, false, time.Now()); took {
		return res
	}
	if _, _, pinched := p.Pinched(); pinched {
		p.PanWindow(dx, dy)
		return res
	}
	w, h, left, top := p.Viewport()
	if box := p.LayoutBox(w, nil); box != nil {
		wide, high := box.Extent()
		if toX, toY := max(0, min(left+dx, wide-w)), max(0, min(top+dy, high-h)); toX != left || toY != top {
			p.ScrollWindow(toX, toY)
		}
	}
	return res
}

// byCode are the keys that a client may name by their Windows code only.
var byCode = map[int]string{8: "Backspace", 9: "Tab", 13: "Enter", 16: "Shift", 17: "Control", 18: "Alt", 27: "Escape", 32: " ",
	33: "PageUp", 34: "PageDown", 35: "End", 36: "Home", 37: "ArrowLeft", 38: "ArrowUp", 39: "ArrowRight", 40: "ArrowDown", 45: "Insert", 46: "Delete"}

// editing are the commands of the protocol and of Ctrl with a letter that a page
// does by itself, by what KeyInputEvent.Key calls them. The clipboard is the window's.
var editing = map[string]string{"selectall": "SelectAll", "undo": "Undo", "redo": "Redo", "ctrl+a": "SelectAll", "ctrl+z": "Undo", "ctrl+y": "Redo"}

// chooses are the keys with a name that a drop-down or a slider takes.
var chooses = []string{"ArrowDown", "ArrowUp", "ArrowLeft", "ArrowRight", "PageDown", "PageUp", "Home", "End", "Enter"}

func (in *input) key(c *Call) (any, error) {
	var a struct {
		Type           string
		Modifiers      int
		Text           string
		UnmodifiedText string
		Key            string
		Place          string `json:"code"`
		Code           *int   `json:"windowsVirtualKeyCode"`
		Native         *int   `json:"nativeVirtualKeyCode"`
		Timestamp      *float64
		IsKeypad       bool
		Location       int
		AutoRepeat     bool
		Commands       []string
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "type"); err != nil {
		return nil, err
	}
	switch a.Type {
	case "keyDown", "keyUp", "rawKeyDown", "char":
	default:
		return nil, invalid("Unexpected event type '%s'", a.Type)
	}
	const most = 4 // UTF-16 units with the 0 at the end (WebKeyboardEvent::kTextLengthCap)
	switch {
	case len(utf16.Encode([]rune(a.Text))) >= most:
		return nil, invalid("Invalid 'text' parameter")
	case len(utf16.Encode([]rune(a.UnmodifiedText))) >= most:
		return nil, invalid("Invalid 'unmodifiedText' parameter")
	case a.Code != nil && (*a.Code < 0 || *a.Code > 0xFFFF):
		return nil, invalid("Invalid 'windowsVirtualKeyCode' parameter")
	case a.Native != nil && *a.Native < 0:
		return nil, invalid("Invalid 'nativeVirtualKeyCode' parameter")
	}
	name := a.Key
	if name == "" && a.Code != nil {
		name = byCode[*a.Code]
	}
	text := a.Text
	client := &content.ClientKey{Key: a.Key, Code: a.Place, Location: a.Location}
	if a.Code != nil {
		client.KeyCode = *a.Code
	}
	if units := utf16.Encode([]rune(text)); len(units) > 0 {
		client.Char = int(units[0])
	}
	if a.IsKeypad {
		client.Location = 3
	} else if a.Location != 1 && a.Location != 2 {
		client.Location = 0
	}
	if text == "\r" || text == "\n" {
		name, text = "Enter", "\r"
	}
	if name == "Escape" && (a.Type == "keyDown" || a.Type == "rawKeyDown") {
		in.others(func(o *Overlay) bool { o.Escape(); return false })
	}
	held := heldOf(a.Modifiers)
	ev := content.KeyInputEvent{Shift: held.Shift, Word: held.Ctrl, Again: a.AutoRepeat, Held: held, Down: true, Client: client}
	named := len([]rune(name)) > 1
	if named {
		ev.Key = name
	} else {
		ev.Text, ev.Name = text, name
		if ev.Text == "" {
			ev.Text = name
		}
	}
	command := ""
	for _, name := range a.Commands {
		command = editing[strings.ToLower(name)]
	}
	if held.Ctrl && !held.Alt && command == "" {
		if command = editing["ctrl+"+strings.ToLower(name)]; held.Shift && command == "Undo" {
			command = "Redo"
		}
	}
	return in.act(c, held, func(p *content.Page, focused *dom.Node) content.ClickResult {
		if p.Dragging() {
			return content.ClickResult{} // the page hears of no input then, and only the person gives up a drag this way
		}
		p.Happens(timeOf(a.Timestamp))
		defer p.Happens(time.Time{})
		p.Held = held
		typing := p.Typing(focused)
		switch {
		case a.Type == "keyUp":
			return p.KeyUp(focused, ev)
		case a.Type == "char": // the page has heard of the key: this is what it types
			if ev.Typed = true; text == "" {
				return content.ClickResult{}
			}
		case command != "" && typing:
			ev.Key, ev.Text, ev.Name = command, "", name
			return p.KeyInput(focused, ev)
		case named && name != "Enter" && !held.Alt && !held.Meta:
		case text == "" || (held.Ctrl || held.Alt || held.Meta) && name != "Enter": // a key that types nothing
			return p.Shortcut(focused, ev)
		}
		if typing || p.TakesArrows(focused) && (ev.Text != "" || slices.Contains(chooses, name)) {
			return p.KeyInput(focused, ev)
		}
		return p.KeyDown(focused, ev)
	})
}

func (in *input) insert(c *Call) (any, error) {
	var a struct{ Text string }
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "text"); err != nil {
		return nil, err
	}
	return in.act(c, content.Held{}, func(p *content.Page, focused *dom.Node) content.ClickResult {
		return p.Commit(focused, a.Text)
	})
}

func (in *input) compose(c *Call) (any, error) {
	var a struct {
		Text     string
		From     int  `json:"selectionStart"`
		To       int  `json:"selectionEnd"`
		Over     *int `json:"replacementStart"`
		OverLast *int `json:"replacementEnd"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "text", "selectionStart", "selectionEnd"); err != nil {
		return nil, err
	}
	var over *[2]int
	if (a.Over == nil) != (a.OverLast == nil) {
		return nil, invalid("Either both replacement start/end are specified or neither.")
	} else if a.Over != nil {
		if *a.Over < 0 || *a.OverLast < 0 {
			return nil, invalid("Replacement start and end must be non-negative.")
		}
		over = &[2]int{min(*a.Over, *a.OverLast), max(*a.Over, *a.OverLast)}
	}
	return in.act(c, content.Held{}, func(p *content.Page, focused *dom.Node) content.ClickResult {
		return p.Compose(focused, a.Text, a.From, a.To, over)
	})
}
