package sh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"godeep/kernel/input"
	"godeep/kernel/ipc"
	"godeep/kernel/proc"
	"godeep/kernel/vt"
	"godeep/kernel/wm"
)

// look: what the desktop believes it shows, for tools that drive it and
// check the result (tools/pdlook): the composed frame as a PNG, the scene
// and every terminal's cells as JSON, and synthetic keys, text and
// clicks. The running desktop serves these on the ipc port "desktop"; the
// builtin is its client, so `ssh godeep look png > shot.png` works from
// any session that shares the kernel's port namespace.

func init() {
	builtins["look"] = builtin{"look state | png | key COMBO... | type TEXT | click X Y [BUTTON]: inspect and drive the running desktop (state as JSON, frame as PNG; COMBO like super+enter, or super alone for a tap; TEXT understands \\n \\r \\e \\t \\\\)", lookCmd}
}

// LookPort is the name of the desktop's inspection port.
const LookPort = "desktop"

// LookReq is a request to the desktop's port.
type LookReq struct {
	Op   string // state, png, key, type, click, move, nudge (X, Y relative, as a trackpad), press, release, shot
	Keys []string
	Text string
	X, Y int
	Btn  int
}

// LookState is `look state`: the compositor's scene plus each terminal.
type LookState struct {
	wm.State
	Terminals []LookTerm
}

// LookTerm is one terminal window's text grid and where it is drawn.
type LookTerm struct {
	Name    string
	Window  int         // index into State.Windows
	Origin  image.Point // screen position of cell (0,0)
	CellW   int
	CellH   int
	Ascent  int
	Cols    int
	Rows    int
	CursorX int
	CursorY int
	Cursor  bool
	Lines   []string // one rune per cell (blank: ' ')
}

func lookCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	usage := errors.New("usage: look state | png | key COMBO... | type TEXT | click X Y [BUTTON]")
	if len(args) == 0 {
		return usage
	}
	req := LookReq{Op: args[0]}
	switch args[0] {
	case "state", "png":
		if len(args) != 1 {
			return usage
		}
	case "key":
		if len(args) < 2 {
			return usage
		}
		req.Keys = args[1:]
		for _, k := range req.Keys {
			if _, _, err := parseCombo(k); err != nil {
				return err
			}
		}
	case "type":
		if len(args) < 2 {
			return usage
		}
		req.Text = unescapeLook(strings.Join(args[1:], " "))
	case "click":
		if len(args) != 3 && len(args) != 4 {
			return usage
		}
		var err error
		if req.X, err = strconv.Atoi(args[1]); err != nil {
			return usage
		}
		if req.Y, err = strconv.Atoi(args[2]); err != nil {
			return usage
		}
		if len(args) == 4 {
			if req.Btn, err = strconv.Atoi(args[3]); err != nil {
				return usage
			}
		}
	default:
		return usage
	}
	port, err := ipc.Lookup[LookReq, []byte](env.Ports, LookPort)
	if err != nil {
		return fmt.Errorf("%w (is a desktop running?)", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := port.Call(ctx, req)
	if err != nil {
		return err
	}
	_, err = env.out().Write(out)
	return err
}

// unescapeLook turns \n \r \e \t \\ into their bytes.
func unescapeLook(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 'e':
			b.WriteByte(0x1b)
		case 't':
			b.WriteByte('\t')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// modBits are the modifiers a combo can end in (`look key super`: a tap of
// Command alone).
var modBits = map[string]byte{
	"super": input.ModLGUI, "cmd": input.ModLGUI, "gui": input.ModLGUI, "win": input.ModLGUI,
	"shift": input.ModLShift, "ctrl": input.ModLCtrl, "control": input.ModLCtrl,
	"alt": input.ModLAlt, "opt": input.ModLAlt, "option": input.ModLAlt,
}

// parseCombo reads "super+shift+enter" into a HID usage and modifiers.
func parseCombo(s string) (uint16, byte, error) {
	parts := strings.Split(strings.ToLower(s), "+")
	var mods byte
	for _, m := range parts[:len(parts)-1] {
		switch m {
		case "super", "cmd", "gui", "win":
			mods |= input.ModLGUI
		case "shift":
			mods |= input.ModLShift
		case "ctrl", "control":
			mods |= input.ModLCtrl
		case "alt", "opt", "option":
			mods |= input.ModLAlt
		default:
			return 0, 0, fmt.Errorf("%s: unknown modifier %q", s, m)
		}
	}
	name := parts[len(parts)-1]
	if bit, ok := modBits[name]; ok { // a modifier alone: its own key
		i := uint16(0)
		for bit>>i != 1 {
			i++
		}
		return input.ModifierUsage + i, mods | bit, nil
	}
	switch name {
	case "return":
		name = "enter"
	case "escape":
		name = "esc"
	case "plus":
		name = "="
	case "minus":
		name = "-"
	}
	for k := 0x04; k <= 0x52; k++ {
		if input.KeyName(byte(k)) == name {
			return uint16(k), mods, nil
		}
	}
	return 0, 0, fmt.Errorf("%s: unknown key %q", s, name)
}

// comboEvents are what a keyboard sends for a combo: the modifiers go down one
// by one, then the key, and all are let go again, the first one last.
func comboEvents(code uint16, mods byte) []input.Event {
	var evs []input.Event
	var held []uint16
	var down byte
	press := func(c uint16) {
		if input.IsModifier(c) {
			down |= 1 << (c - input.ModifierUsage)
		}
		evs = append(evs, input.Event{Kind: input.KeyDown, Code: c, Mods: down})
		held = append(held, c)
	}
	for i := uint16(0); i < 8; i++ {
		if c := input.ModifierUsage + i; mods&(1<<i) != 0 && c != code {
			press(c)
		}
	}
	press(code)
	for i := len(held) - 1; i >= 0; i-- {
		if input.IsModifier(held[i]) {
			down &^= 1 << (held[i] - input.ModifierUsage)
		}
		evs = append(evs, input.Event{Kind: input.KeyUp, Code: held[i], Mods: down})
	}
	return evs
}

// serveLook publishes the desktop's inspection port until ctx ends. A
// second desktop (the name is taken) runs without one.
func (dk *desktop) serveLook(ctx context.Context) {
	if dk.env.Ports == nil {
		return
	}
	port := ipc.NewPort[LookReq, []byte](LookPort)
	unpublish, err := dk.env.Ports.Publish(port)
	if err != nil {
		return
	}
	defer unpublish()
	port.Serve(ctx, func(cctx context.Context, r LookReq) ([]byte, error) {
		if r.Op != "state" && r.Op != "png" && r.Op != "nv12" {
			dk.touched() // someone at another computer
			if r.Op != "shot" {
				dk.env.Driven.now()
			}
		}
		return dk.look(ctx, cctx, r)
	})
}

// did is called for every event of the input devices and of other computers.
func (dk *desktop) did(program bool) {
	dk.touched()
	if program {
		dk.env.Driven.now()
	}
}

// driven is when a program last gave the desktop input.
type driven struct{ at atomic.Int64 }

func (d *driven) now() {
	if d != nil {
		d.at.Store(time.Now().UnixNano())
	}
}

// since reports whether that was after a page was opened at t, or in the
// minute before: it can have opened the page.
func (d *driven) since(t time.Time) bool {
	at := int64(0)
	if d != nil {
		at = d.at.Load()
	}
	return at != 0 && at > t.Add(-time.Minute).UnixNano()
}

func (dk *desktop) look(ctx, cctx context.Context, r LookReq) ([]byte, error) {
	switch r.Op {
	case "state":
		s, err := dk.lookState(cctx)
		if err != nil {
			return nil, err
		}
		b, err := json.MarshalIndent(s, "", " ")
		return append(b, '\n'), err
	case "png":
		img, err := dk.m.Snapshot(cctx)
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	case "nv12":
		img, err := dk.m.Snapshot(cctx)
		if err != nil {
			return nil, err
		}
		return encodeNV12Frame(img), nil
	case "shot": // the screenshot command; a region or window waits for the person
		dk.shoot(ctx, r.Text)
		return nil, nil
	case "nudge":
		dk.m.Input(input.Event{Kind: input.Motion, DX: int32(r.X), DY: int32(r.Y), Time: time.Now()})
		return nil, nil
	case "move", "press", "release": // the pointer, for drags
		sz := dk.m.Size()
		if r.Op == "move" {
			dk.m.Input(input.Event{Kind: input.Absolute, X: int32((r.X*input.AbsMax + (sz.X-1)/2) / max(1, sz.X-1)), Y: int32((r.Y*input.AbsMax + (sz.Y-1)/2) / max(1, sz.Y-1)), Time: time.Now()})
			return nil, nil
		}
		dk.m.Input(input.Event{Kind: input.Button, Code: uint16(r.Btn), Down: r.Op == "press", Time: time.Now()})
		return nil, nil
	case "key":
		var evs []input.Event
		for _, k := range r.Keys { // all are read before any is pressed
			code, mods, err := parseCombo(k)
			if err != nil {
				return nil, err
			}
			evs = append(evs, comboEvents(code, mods)...)
		}
		for _, e := range evs {
			e.Time = time.Now()
			dk.m.Input(e)
		}
		return nil, nil
	case "type":
		t := dk.focused(cctx)
		if t == nil {
			return nil, errors.New("no focused terminal")
		}
		for _, b := range []byte(r.Text) {
			if b == '\n' {
				b = '\r'
			}
			select {
			case t.in <- b:
			case <-t.p.Done():
				return nil, errors.New("terminal closed")
			case <-cctx.Done():
				return nil, cctx.Err()
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return nil, nil
	case "click":
		sz := dk.m.Size()
		if r.X < 0 || r.Y < 0 || r.X >= sz.X || r.Y >= sz.Y {
			return nil, fmt.Errorf("click %d,%d: off the %dx%d screen", r.X, r.Y, sz.X, sz.Y)
		}
		ax := int32((r.X*input.AbsMax + (sz.X-1)/2) / max(1, sz.X-1))
		ay := int32((r.Y*input.AbsMax + (sz.Y-1)/2) / max(1, sz.Y-1))
		dk.m.Input(input.Event{Kind: input.Absolute, X: ax, Y: ay, Time: time.Now()})
		dk.m.Input(input.Event{Kind: input.Button, Code: uint16(r.Btn), Down: true, Time: time.Now()})
		dk.m.Input(input.Event{Kind: input.Button, Code: uint16(r.Btn), Down: false, Time: time.Now()})
		return nil, nil
	}
	return nil, fmt.Errorf("look: unknown op %q", r.Op)
}

func (dk *desktop) lookState(ctx context.Context) (LookState, error) {
	s, err := dk.m.Inspect(ctx)
	if err != nil {
		return LookState{}, err
	}
	out := LookState{State: s}
	dk.mu.Lock()
	terms := make(map[*wm.Window]*terminal, len(dk.terms))
	for w, t := range dk.terms {
		terms[w] = t
	}
	dk.mu.Unlock()
	st := dk.style.Load()
	pad := st.pad
	for i, w := range s.Windows {
		t := terms[w.Window]
		if t == nil {
			continue
		}
		lt := LookTerm{Name: t.p.Name, Window: i, Origin: w.Content.Min.Add(image.Pt(pad, pad)),
			CellW: st.mono.Advance, CellH: st.mono.Height, Ascent: st.mono.Ascent}
		t.screen.Peek(func(sc vt.Screen) {
			lt.Rows = len(sc.Rows)
			lt.CursorX, lt.CursorY, lt.Cursor = sc.CursorX, sc.CursorY, sc.CursorOn
			for _, row := range sc.Rows {
				lt.Cols = max(lt.Cols, len(row))
				rs := make([]rune, len(row))
				for x, c := range row {
					rs[x] = c.R
					if c.R == 0 {
						rs[x] = ' '
					}
				}
				lt.Lines = append(lt.Lines, string(rs))
			}
		})
		out.Terminals = append(out.Terminals, lt)
	}
	return out, nil
}
