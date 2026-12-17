package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/net/bluetooth"
)

// openBTWindow opens the Gio Bluetooth devices & fast pairing window.
func openBTWindow(ctx context.Context, env Env, p *proc.Proc, open func(context.Context, string, func(*material.Theme, func()) GioApp) error) error {
	return open(ctx, "Bluetooth", func(th *material.Theme, closeFn func()) GioApp {
		return newBTGioApp(ctx, env, p, th, closeFn)
	})
}

type btPromptKind int

const (
	btPromptNone btPromptKind = iota
	btPromptDisplay
	btPromptConfirm
	btPromptPasskey
)

type btPromptState struct {
	kind    btPromptKind
	peer    string
	number  uint32
	confirm chan bool
	passkey chan uint32
	cancel  chan struct{}
}

type btGioApp struct {
	env     Env
	p       *proc.Proc
	th      *material.Theme
	closeFn func()
	poke    func() // wakes the window this is a part of (Settings); nil: its own

	appCtx    context.Context
	appCancel context.CancelFunc
	wake      chan struct{}

	mu         sync.Mutex
	host       *bluetooth.Host
	snap       bluetooth.HostSnap
	bonds      []bluetooth.Bond
	nearby     []*bluetooth.Adv
	scanning   bool
	scanCancel context.CancelFunc
	busyAddr   string // address currently pairing/connecting/disconnecting
	busyVerb   string // "Pairing", "Connecting", ...
	statusText string
	statusKind int // 0=info, 1=ok, 2=err
	prompt     *btPromptState

	// UI-goroutine-only widget state
	closed      bool
	showUnnamed bool
	list        widget.List
	scanBtn     widget.Clickable
	unnamedBtn  widget.Clickable
	confirmYes  widget.Clickable
	confirmNo   widget.Clickable
	passSubmit  widget.Clickable
	passCancel  widget.Clickable
	passEdit    widget.Editor
	rowBtns     map[string]*widget.Clickable
	power       widget.Bool
	powerBusy   bool   // switching (under mu)
	renaming    string // the address whose new name is being typed
	nameEdit    widget.Editor
}

func newBTGioApp(parentCtx context.Context, env Env, p *proc.Proc, th *material.Theme, closeFn func()) *btGioApp {
	ctx, cancel := context.WithCancel(parentCtx)
	a := &btGioApp{
		env:        env,
		p:          p,
		th:         th,
		closeFn:    closeFn,
		appCtx:     ctx,
		appCancel:  cancel,
		wake:       make(chan struct{}, 1),
		statusText: "Looking for Bluetooth controller...",
		rowBtns:    map[string]*widget.Clickable{},
	}
	a.list.Axis = layout.Vertical
	a.passEdit.SingleLine = true
	a.passEdit.Submit = true
	a.nameEdit.SingleLine, a.nameEdit.Submit = true, true
	a.spawn(a.bootstrap)
	return a
}

func (a *btGioApp) Wake() <-chan struct{} { return a.wake }

func (a *btGioApp) notify() {
	if a.poke != nil {
		a.poke()
		return
	}
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *btGioApp) spawn(fn func(context.Context)) {
	if a.p != nil {
		a.p.Go(func(pctx context.Context) {
			ctx, cancel := context.WithCancel(a.appCtx)
			defer cancel()
			stop := context.AfterFunc(pctx, cancel)
			defer stop()
			fn(ctx)
		})
		return
	}
	// Fallback only for unit tests with nil Proc.
	fn(a.appCtx)
}

func (a *btGioApp) Closed() {
	a.mu.Lock()
	if a.scanCancel != nil {
		a.scanCancel()
		a.scanCancel = nil
	}
	if a.prompt != nil && a.prompt.cancel != nil {
		select {
		case <-a.prompt.cancel:
		default:
			close(a.prompt.cancel)
		}
		a.prompt = nil
	}
	a.mu.Unlock()
	a.appCancel()
}

func (a *btGioApp) setStatus(kind int, msg string) {
	a.mu.Lock()
	a.statusKind = kind
	a.statusText = msg
	a.mu.Unlock()
	a.notify()
}

// bootstrap waits for the controller, ensures saved bonds are loaded from
// GODEEPDATA, starts a live scan, and polls host state every second.
func (a *btGioApp) bootstrap(ctx context.Context) {
	h, err := findBluetooth(ctx, a.env)
	if err != nil {
		if ctx.Err() == nil {
			a.setStatus(2, err.Error())
		}
		return
	}
	_ = btUseStore(ctx, a.env, h)
	a.mu.Lock()
	a.host = h
	a.snap = h.Snapshot()
	a.bonds = h.Bonds()
	a.nearby = h.LastScan()
	a.statusKind = 0
	if len(a.bonds) > 0 && len(a.snap.Conns) == 0 {
		a.statusText = "Waiting for paired devices (move mouse to reconnect) — click Scan to pair a new device"
	} else if len(a.snap.Conns) > 0 {
		a.statusText = "Connected — click Scan to pair another device"
	} else {
		a.statusText = "Scanning for nearby devices..."
	}
	shouldAutoScan := len(a.bonds) == 0
	a.mu.Unlock()
	a.notify()

	// Only auto-start scanning when there are no saved bonds yet; when bonded
	// devices like MX Master 3S exist, keep keeper's accept-list autoconnect
	// active so moving the mouse reconnects immediately.
	if shouldAutoScan {
		a.startScan()
	}

	// Keep connected/battery/bond state fresh while the window is open.
	tk := time.NewTicker(time.Second)
	defer tk.Stop()
	for {
		select {
		case <-tk.C:
			a.refreshHost()
		case <-ctx.Done():
			return
		}
	}
}

func (a *btGioApp) refreshHost() {
	a.mu.Lock()
	h := a.host
	a.mu.Unlock()
	if h == nil {
		return
	}
	snap := h.Snapshot()
	bonds := h.Bonds()
	a.mu.Lock()
	a.snap = snap
	a.bonds = bonds
	a.mu.Unlock()
	a.notify()
}

// doPower turns Bluetooth on or off, for good (the pref radios).
func (a *btGioApp) doPower(on bool) {
	a.mu.Lock()
	if a.powerBusy {
		a.mu.Unlock()
		return
	}
	a.powerBusy = true
	a.mu.Unlock()
	if !on {
		a.stopScan()
	}
	a.spawn(func(ctx context.Context) {
		err := setRadios(ctx, a.env, func(r *radiosPref) { r.BluetoothOff = !on })
		a.mu.Lock()
		a.powerBusy = false
		a.mu.Unlock()
		switch {
		case err != nil:
			a.setStatus(2, err.Error())
		case on:
			a.setStatus(0, "Bluetooth is on: paired devices reconnect when they're used")
		default:
			a.setStatus(0, "Bluetooth is off")
		}
		a.refreshHost()
	})
}

// doRename gives a paired device another name.
func (a *btGioApp) doRename(addrStr, name string) {
	a.mu.Lock()
	h := a.host
	a.mu.Unlock()
	a.renaming = ""
	if h == nil {
		return
	}
	a.spawn(func(ctx context.Context) {
		addr, err := bluetooth.ParseAddr(addrStr)
		if err == nil {
			err = h.Rename(ctx, addr, name)
		}
		if err != nil {
			a.setStatus(2, "Rename: "+err.Error())
		}
		a.refreshHost()
	})
}

func (a *btGioApp) startScan() {
	a.mu.Lock()
	h := a.host
	if h == nil || a.snap.Off {
		a.mu.Unlock()
		return
	}
	if a.scanCancel != nil {
		a.scanCancel()
		a.scanCancel = nil
	}
	sctx, cancel := context.WithCancel(a.appCtx)
	a.scanCancel = cancel
	a.scanning = true
	a.statusKind = 0
	a.statusText = "Scanning for nearby LE and classic devices..."
	a.mu.Unlock()
	a.notify()

	a.spawn(func(context.Context) {
		defer cancel()
		list, err := h.ScanStream(sctx, 25*time.Second, func(live []*bluetooth.Adv) {
			a.mu.Lock()
			a.nearby = live
			a.mu.Unlock()
			a.notify()
		})
		a.mu.Lock()
		if len(list) > 0 {
			a.nearby = list
		}
		a.scanning = false
		a.scanCancel = nil
		if err != nil && !errors.Is(err, context.Canceled) && a.appCtx.Err() == nil {
			a.statusKind = 2
			a.statusText = "Scan: " + err.Error()
		} else if a.statusKind == 0 && strings.HasPrefix(a.statusText, "Scanning") {
			a.statusText = fmt.Sprintf("Scan complete (%d nearby)", len(a.nearby))
		}
		a.mu.Unlock()
		a.notify()
	})
}

func (a *btGioApp) stopScan() {
	a.mu.Lock()
	cancel := a.scanCancel
	a.scanCancel = nil
	a.scanning = false
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.notify()
}

func (a *btGioApp) doConnect(addrStr, name string) {
	a.mu.Lock()
	h := a.host
	if h == nil || a.busyAddr != "" {
		a.mu.Unlock()
		return
	}
	a.busyAddr = addrStr
	a.busyVerb = "Connecting"
	a.statusKind = 0
	a.statusText = "Connecting to " + btDisplayName(name, addrStr) + " (move it if asleep)..."
	a.mu.Unlock()
	a.stopScan()

	a.spawn(func(ctx context.Context) {
		defer func() {
			a.mu.Lock()
			a.busyAddr = ""
			a.busyVerb = ""
			a.mu.Unlock()
			a.refreshHost()
		}()
		addr, err := bluetooth.ParseAddr(addrStr)
		if err != nil {
			a.setStatus(2, err.Error())
			return
		}
		for _, b := range h.Bonds() {
			if strings.EqualFold(b.Addr, addr.String()) {
				addr.Random = b.AddrType == "random"
			}
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := h.Connect(cctx, addr); err != nil {
			a.setStatus(2, "Connect failed: "+err.Error())
			return
		}
		a.setStatus(1, "Connected to "+btDisplayName(name, addrStr))
	})
}

func (a *btGioApp) doDisconnect(addrStr, name string) {
	a.mu.Lock()
	h := a.host
	if h == nil || a.busyAddr != "" {
		a.mu.Unlock()
		return
	}
	a.busyAddr = addrStr
	a.busyVerb = "Disconnecting"
	a.statusKind = 0
	a.statusText = "Disconnecting " + btDisplayName(name, addrStr) + "..."
	a.mu.Unlock()
	a.notify()

	a.spawn(func(ctx context.Context) {
		defer func() {
			a.mu.Lock()
			a.busyAddr = ""
			a.busyVerb = ""
			a.mu.Unlock()
			a.refreshHost()
		}()
		addr, err := bluetooth.ParseAddr(addrStr)
		if err != nil {
			a.setStatus(2, err.Error())
			return
		}
		if err := h.Disconnect(ctx, addr); err != nil {
			a.setStatus(2, err.Error())
			return
		}
		a.setStatus(0, "Disconnected "+btDisplayName(name, addrStr))
	})
}

func (a *btGioApp) doForget(addrStr, name string) {
	a.mu.Lock()
	h := a.host
	if h == nil || a.busyAddr != "" {
		a.mu.Unlock()
		return
	}
	a.busyAddr = addrStr
	a.busyVerb = "Removing"
	a.mu.Unlock()
	a.notify()

	a.spawn(func(ctx context.Context) {
		defer func() {
			a.mu.Lock()
			a.busyAddr = ""
			a.busyVerb = ""
			a.mu.Unlock()
			a.refreshHost()
		}()
		addr, err := bluetooth.ParseAddr(addrStr)
		if err != nil {
			a.setStatus(2, err.Error())
			return
		}
		if err := h.Forget(ctx, addr); err != nil {
			a.setStatus(2, err.Error())
			return
		}
		a.setStatus(0, "Forgot "+btDisplayName(name, addrStr))
	})
}

func (a *btGioApp) doPair(adv *bluetooth.Adv) {
	if adv == nil {
		return
	}
	addrStr := adv.Addr.String()
	a.mu.Lock()
	h := a.host
	if h == nil || a.busyAddr != "" {
		a.mu.Unlock()
		return
	}
	a.busyAddr = addrStr
	a.busyVerb = "Pairing"
	a.statusKind = 0
	a.statusText = "Pairing with " + btDisplayName(adv.Name, addrStr) + "..."
	a.mu.Unlock()
	a.stopScan()

	a.spawn(func(ctx context.Context) {
		defer func() {
			a.mu.Lock()
			a.busyAddr = ""
			a.busyVerb = ""
			a.prompt = nil
			a.mu.Unlock()
			a.refreshHost()
		}()
		if !h.HasStore() {
			_ = btUseStore(ctx, a.env, h)
		}
		pctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		b, err := h.Pair(pctx, adv.Addr, adv.Name, btGioAgent{app: a})
		if err != nil {
			a.setStatus(2, "Pair failed: "+err.Error())
			return
		}
		label := btDisplayName(adv.Name, addrStr)
		if b != nil && b.Name != "" {
			label = b.Name
		}
		a.setStatus(1, "Paired and connected: "+label)
	})
}

// btGioAgent bridges bluetooth.Agent pairing prompts to the Gio window.
type btGioAgent struct {
	app *btGioApp
}

func (ag btGioAgent) DisplayPasskey(peer bluetooth.Addr, k uint32) {
	ag.app.mu.Lock()
	ag.app.prompt = &btPromptState{
		kind:   btPromptDisplay,
		peer:   peer.String(),
		number: k,
	}
	ag.app.statusKind = 0
	ag.app.statusText = fmt.Sprintf("Type %06d on %s, then press Enter", k, peer)
	ag.app.mu.Unlock()
	ag.app.notify()
}

func (ag btGioAgent) Confirm(ctx context.Context, peer bluetooth.Addr, n uint32) (bool, error) {
	p := &btPromptState{
		kind:    btPromptConfirm,
		peer:    peer.String(),
		number:  n,
		confirm: make(chan bool, 1),
		cancel:  make(chan struct{}),
	}
	ag.app.mu.Lock()
	ag.app.prompt = p
	ag.app.mu.Unlock()
	ag.app.notify()
	defer func() {
		ag.app.mu.Lock()
		if ag.app.prompt == p {
			ag.app.prompt = nil
		}
		ag.app.mu.Unlock()
		ag.app.notify()
	}()
	select {
	case ok := <-p.confirm:
		return ok, nil
	case <-p.cancel:
		return false, context.Canceled
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (ag btGioAgent) EnterPasskey(ctx context.Context, peer bluetooth.Addr) (uint32, error) {
	p := &btPromptState{
		kind:    btPromptPasskey,
		peer:    peer.String(),
		passkey: make(chan uint32, 1),
		cancel:  make(chan struct{}),
	}
	ag.app.mu.Lock()
	ag.app.prompt = p
	ag.app.mu.Unlock()
	ag.app.notify()
	defer func() {
		ag.app.mu.Lock()
		if ag.app.prompt == p {
			ag.app.prompt = nil
		}
		ag.app.mu.Unlock()
		ag.app.notify()
	}()
	select {
	case k := <-p.passkey:
		return k, nil
	case <-p.cancel:
		return 0, context.Canceled
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func (a *btGioApp) btn(id string) *widget.Clickable {
	b := a.rowBtns[id]
	if b == nil {
		b = &widget.Clickable{}
		a.rowBtns[id] = b
	}
	return b
}

func (a *btGioApp) Frame(gtx layout.Context) {
	// Esc closes the Bluetooth window cleanly.
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press && !a.closed {
			a.closed = true
			if a.closeFn != nil {
				a.closeFn()
			}
			return
		}
	}

	// Snapshot shared state once per frame.
	a.mu.Lock()
	host := a.host
	snap := a.snap
	bonds := append([]bluetooth.Bond(nil), a.bonds...)
	nearbyRaw := append([]*bluetooth.Adv(nil), a.nearby...)
	scanning := a.scanning
	busyAddr := a.busyAddr
	busyVerb := a.busyVerb
	statusText := a.statusText
	statusKind := a.statusKind
	prompt := a.prompt
	a.mu.Unlock()

	if a.scanBtn.Clicked(gtx) {
		if scanning {
			a.stopScan()
		} else {
			a.startScan()
		}
	}
	if a.unnamedBtn.Clicked(gtx) {
		a.showUnnamed = !a.showUnnamed
	}

	// Handle interactive pairing prompt actions.
	if prompt != nil {
		switch prompt.kind {
		case btPromptConfirm:
			if a.confirmYes.Clicked(gtx) {
				select {
				case prompt.confirm <- true:
				default:
				}
			}
			if a.confirmNo.Clicked(gtx) {
				select {
				case prompt.confirm <- false:
				default:
				}
			}
		case btPromptPasskey:
			submitted := a.passSubmit.Clicked(gtx)
			for {
				ev, ok := a.passEdit.Update(gtx)
				if !ok {
					break
				}
				if _, ok := ev.(widget.SubmitEvent); ok {
					submitted = true
				}
			}
			if submitted {
				txt := strings.TrimSpace(a.passEdit.Text())
				if k, err := strconv.ParseUint(txt, 10, 32); err == nil && k <= 999999 {
					a.passEdit.SetText("")
					select {
					case prompt.passkey <- uint32(k):
					default:
					}
				} else {
					a.setStatus(2, "Passkey must be up to 6 digits")
				}
			}
			if a.passCancel.Clicked(gtx) {
				a.passEdit.SetText("")
				select {
				case <-prompt.cancel:
				default:
					close(prompt.cancel)
				}
			}
		}
	}

	// Palette derived cleanly from the desktop's theme.
	bg := a.th.Bg
	fg := a.th.Fg
	accent := a.th.ContrastBg
	cardBG := btShiftColor(bg, 14)
	cardBorder := btShiftColor(bg, 34)
	muted := btMixColor(fg, bg, 0.45)
	okColor := color.NRGBA{R: 0x9e, G: 0xce, B: 0x6a, A: 0xff}
	errColor := color.NRGBA{R: 0xf7, G: 0x76, B: 0x8e, A: 0xff}
	warnColor := color.NRGBA{R: 0xe0, G: 0xaf, B: 0x68, A: 0xff}

	paint.Fill(gtx.Ops, bg)

	// Connected lookup by upper-case address.
	connByAddr := map[string]bluetooth.ConnSnap{}
	for _, c := range snap.Conns {
		connByAddr[strings.ToUpper(c.Addr)] = c
	}
	bondedSet := map[string]bool{}
	for _, b := range bonds {
		bondedSet[strings.ToUpper(b.Addr)] = true
	}
	seenByAddr := map[string]*bluetooth.Adv{}
	for _, adv := range nearbyRaw {
		if adv == nil {
			continue
		}
		seenByAddr[strings.ToUpper(adv.Addr.String())] = adv
		if adv.Bonded != "" {
			seenByAddr[strings.ToUpper(adv.Bonded)] = adv
		}
	}

	// Sort nearby devices: named HID first, then named, then unnamed HID, then RSSI.
	nearby, hiddenUnnamed := btFilterAndSortNearby(nearbyRaw, bondedSet, a.showUnnamed)

	// Build flat scrollable rows.
	var rows []layout.Widget

	// 1. Interactive pairing prompt card (if active)
	if prompt != nil {
		p := prompt
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return btCard(gtx, btMixColor(accent, bg, 0.14), accent, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body1(a.th, "Pairing verification · "+p.peer)
						lbl.Font.Weight = font.Bold
						lbl.Color = accent
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						switch p.kind {
						case btPromptDisplay:
							lbl := material.H5(a.th, fmt.Sprintf("Type %06d and press Enter", p.number))
							lbl.Color = fg
							return lbl.Layout(gtx)
						case btPromptConfirm:
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									lbl := material.H5(a.th, fmt.Sprintf("Code: %06d", p.number))
									lbl.Color = fg
									return lbl.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									b := material.Button(a.th, &a.confirmYes, "Confirm")
									b.Background = okColor
									b.Color = bg
									return b.Layout(gtx)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									b := material.Button(a.th, &a.confirmNo, "Reject")
									b.Background = errColor
									b.Color = bg
									return b.Layout(gtx)
								}),
							)
						case btPromptPasskey:
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									e := material.Editor(a.th, &a.passEdit, "6-digit passkey")
									return widget.Border{Color: accent, CornerRadius: unit.Dp(6), Width: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return layout.UniformInset(unit.Dp(8)).Layout(gtx, e.Layout)
									})
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									b := material.Button(a.th, &a.passSubmit, "Pair")
									b.Background = accent
									b.Color = bg
									return b.Layout(gtx)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									b := material.Button(a.th, &a.passCancel, "Cancel")
									b.Background = cardBorder
									b.Color = fg
									return b.Layout(gtx)
								}),
							)
						}
						return layout.Dimensions{}
					}),
				)
			})
		})
	}

	// The switch.
	a.mu.Lock()
	known, powerBusy := a.host != nil, a.powerBusy
	a.mu.Unlock()
	if known {
		if a.power.Update(gtx) {
			a.doPower(a.power.Value)
		} else if !powerBusy {
			a.power.Value = !snap.Off
		}
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return btCard(gtx, cardBG, cardBorder, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, material.Body1(a.th, "Bluetooth").Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						s := material.Switch(a.th, &a.power, "Bluetooth")
						s.Color.Enabled, s.Color.Disabled, s.Color.Track = accent, muted, btShiftColor(bg, 40)
						return s.Layout(gtx)
					}))
			})
		})
		if snap.Off { // nothing else to do
			bonds, nearby = nil, nil
		}
	}

	// 2. Section: My Devices (Connected & Paired)
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		title := fmt.Sprintf("MY DEVICES (%d)", len(bonds))
		lbl := material.Caption(a.th, title)
		lbl.Font.Weight = font.Bold
		lbl.Color = muted
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, lbl.Layout)
	})
	if len(bonds) == 0 {
		none := "No paired devices yet. Put a mouse, keyboard, or peripheral in pairing mode and click Pair below."
		if snap.Off {
			none = "Bluetooth is off."
		}
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return btCard(gtx, cardBG, cardBorder, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(a.th, none)
				lbl.Color = muted
				return lbl.Layout(gtx)
			})
		})
	}
	for _, b := range bonds {
		bond := b
		addrUpper := strings.ToUpper(bond.Addr)
		conn, connected := connByAddr[addrUpper]
		adv := seenByAddr[addrUpper]
		isBusy := strings.EqualFold(busyAddr, bond.Addr)
		connBtn := a.btn("conn:" + addrUpper)
		forgetBtn := a.btn("forget:" + addrUpper)
		if connBtn.Clicked(gtx) && !isBusy {
			if connected {
				a.doDisconnect(bond.Addr, bond.Name)
			} else {
				a.doConnect(bond.Addr, bond.Name)
			}
		}
		if forgetBtn.Clicked(gtx) && !isBusy {
			a.doForget(bond.Addr, bond.Name)
		}
		renameBtn := a.btn("rename:" + addrUpper)
		renaming := a.renaming == addrUpper
		if renameBtn.Clicked(gtx) {
			if renaming {
				a.doRename(bond.Addr, a.nameEdit.Text())
			} else {
				a.renaming = addrUpper
				a.nameEdit.SetText(btDisplayName(bond.Name, bond.Addr))
				a.nameEdit.SetCaret(a.nameEdit.Len(), 0)
				gtx.Execute(key.FocusCmd{Tag: &a.nameEdit})
			}
		}
		if renaming {
			for {
				ev, ok := a.nameEdit.Update(gtx)
				if !ok {
					break
				}
				if _, ok := ev.(widget.SubmitEvent); ok {
					a.doRename(bond.Addr, a.nameEdit.Text())
				}
			}
		}
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			border := cardBorder
			if connected {
				border = okColor
			}
			return btCard(gtx, cardBG, border, func(gtx layout.Context) layout.Dimensions {
				name := btDisplayName(bond.Name, bond.Addr)
				meta := bond.Addr + " · " + btBondKind(bond)
				if connected {
					if conn.Battery >= 0 {
						meta = fmt.Sprintf("Connected · %d%% battery · %s", conn.Battery, meta)
					} else {
						meta = "Connected · " + meta
					}
				} else if isBusy {
					meta = busyVerb + "... · " + meta
				} else if adv != nil {
					meta = fmt.Sprintf("Advertising now (%d dBm) · %s", adv.RSSI, meta)
				} else {
					meta = "Paired (move or wake to auto-connect) · " + meta
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dot := muted
						if connected {
							dot = okColor
						} else if adv != nil {
							dot = accent
						}
						return btDot(gtx, dot)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if renaming {
									return material.Editor(a.th, &a.nameEdit, "Name").Layout(gtx)
								}
								lbl := material.Body1(a.th, name)
								lbl.Font.Weight = font.Bold
								lbl.Color = fg
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Caption(a.th, meta)
								if connected {
									lbl.Color = okColor
								} else if adv != nil {
									lbl.Color = accent
								} else {
									lbl.Color = muted
								}
								return lbl.Layout(gtx)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := "Connect"
						btnBG, btnFG := accent, bg
						if connected {
							label = "Disconnect"
							btnBG, btnFG = cardBorder, fg
						} else if isBusy {
							label = busyVerb + "..."
							btnBG, btnFG = cardBorder, muted
						}
						btn := material.Button(a.th, connBtn, label)
						btn.Background = btnBG
						btn.Color = btnFG
						btn.Inset = layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}
						return btn.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := "Rename"
						if renaming {
							label = "Save"
						}
						btn := material.Button(a.th, renameBtn, label)
						btn.Background, btn.Color = cardBorder, fg
						btn.Inset = layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}
						return btn.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := material.Button(a.th, forgetBtn, "Forget")
						btn.Background = cardBorder
						btn.Color = errColor
						btn.Inset = layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}
						return btn.Layout(gtx)
					}),
				)
			})
		})
	}

	if snap.Off {
		scanning, hiddenUnnamed = false, 0
	}
	// 3. Section: Nearby Devices (Live Scan)
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					hdr := fmt.Sprintf("NEARBY DEVICES (%d)", len(nearby))
					if scanning {
						hdr += " · live"
					}
					lbl := material.Caption(a.th, hdr)
					lbl.Font.Weight = font.Bold
					lbl.Color = muted
					return lbl.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if hiddenUnnamed == 0 && !a.showUnnamed {
						return layout.Dimensions{}
					}
					label := fmt.Sprintf("Show unnamed (%d)", hiddenUnnamed)
					if a.showUnnamed {
						label = "Hide unnamed"
					}
					btn := material.Button(a.th, &a.unnamedBtn, label)
					btn.Background = cardBG
					btn.Color = muted
					btn.TextSize = unit.Sp(11)
					btn.Inset = layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(8)}
					return btn.Layout(gtx)
				}),
			)
		})
	})

	if len(nearby) == 0 {
		msg := "Click Scan to discover nearby Bluetooth devices."
		if snap.Off {
			msg = "Turn Bluetooth on to look for devices."
		}
		if scanning {
			msg = "Listening for nearby devices... Put your mouse or keyboard in pairing mode."
		}
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return btCard(gtx, cardBG, cardBorder, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(a.th, msg)
				lbl.Color = muted
				return lbl.Layout(gtx)
			})
		})
	}

	for _, advPtr := range nearby {
		adv := advPtr
		addrStr := adv.Addr.String()
		addrUpper := strings.ToUpper(addrStr)
		isBusy := strings.EqualFold(busyAddr, addrStr)
		pairBtn := a.btn("pair:" + addrUpper)
		if pairBtn.Clicked(gtx) && !isBusy && adv.Connectable {
			a.doPair(adv)
		}
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			border := cardBorder
			if adv.HID() {
				border = btMixColor(accent, cardBorder, 0.5)
			}
			return btCard(gtx, cardBG, border, func(gtx layout.Context) layout.Dimensions {
				name := btDisplayName(adv.Name, addrStr)
				tag := btAdvBadge(adv)
				sig := btSignalBars(adv.RSSI)
				meta := fmt.Sprintf("%s · %s · %s (%d dBm)", addrStr, tag, sig, adv.RSSI)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body1(a.th, name)
								if adv.Name != "" {
									lbl.Font.Weight = font.Bold
									lbl.Color = fg
								} else {
									lbl.Color = muted
								}
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Caption(a.th, meta)
								if adv.HID() {
									lbl.Color = accent
								} else {
									lbl.Color = muted
								}
								return lbl.Layout(gtx)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := "Pair"
						btnBG, btnFG := accent, bg
						if isBusy {
							label = busyVerb + "..."
							btnBG, btnFG = cardBorder, muted
						} else if !adv.Connectable {
							label = "Beacon"
							btnBG, btnFG = cardBG, muted
						}
						btn := material.Button(a.th, pairBtn, label)
						btn.Background = btnBG
						btn.Color = btnFG
						btn.Inset = layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(14), Right: unit.Dp(14)}
						return btn.Layout(gtx)
					}),
				)
			})
		})
	}

	// Main layout: Header + Scrollable List + Footer.
	layout.UniformInset(unit.Dp(20)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			// Header
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				sub := "Waiting for controller..."
				if host != nil {
					sub = fmt.Sprintf("%s · %s · %s", host.Name(), host.Address(), snap.State)
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.H5(a.th, "Bluetooth")
								lbl.Font.Weight = font.Bold
								lbl.Color = fg
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Caption(a.th, sub)
								lbl.Color = muted
								return lbl.Layout(gtx)
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := "Scan"
						btnBG, btnFG := accent, bg
						if scanning {
							label = "Stop Scan"
							btnBG, btnFG = warnColor, bg
						}
						btn := material.Button(a.th, &a.scanBtn, label)
						btn.Background = btnBG
						btn.Color = btnFG
						btn.Inset = layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(16), Right: unit.Dp(16)}
						return btn.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
			// Scrollable body
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return material.List(a.th, &a.list).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
					return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, rows[i])
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			// Footer status bar
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Caption(a.th, statusText)
						switch statusKind {
						case 1:
							lbl.Color = okColor
						case 2:
							lbl.Color = errColor
						default:
							lbl.Color = muted
						}
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Caption(a.th, "Esc to close")
						lbl.Color = muted
						return lbl.Layout(gtx)
					}),
				)
			}),
		)
	})
}

// btFilterAndSortNearby removes already-bonded devices, optionally hides
// unnamed non-HID beacons, and ranks named HID devices first, then named
// devices, then strongest signal.
func btFilterAndSortNearby(raw []*bluetooth.Adv, bonded map[string]bool, showUnnamed bool) (visible []*bluetooth.Adv, hidden int) {
	for _, adv := range raw {
		if adv == nil {
			continue
		}
		if adv.Bonded != "" || bonded[strings.ToUpper(adv.Addr.String())] {
			continue
		}
		if adv.Name == "" && !adv.HID() && !showUnnamed {
			hidden++
			continue
		}
		visible = append(visible, adv)
	}
	rank := func(adv *bluetooth.Adv) int {
		switch {
		case adv.HID() && adv.Name != "":
			return 0
		case adv.Name != "" && adv.Connectable:
			return 1
		case adv.HID():
			return 2
		case adv.Name != "":
			return 3
		case adv.Connectable:
			return 4
		default:
			return 5
		}
	}
	sort.Slice(visible, func(i, j int) bool {
		ri, rj := rank(visible[i]), rank(visible[j])
		if ri != rj {
			return ri < rj
		}
		if visible[i].RSSI != visible[j].RSSI {
			return visible[i].RSSI > visible[j].RSSI
		}
		return visible[i].Addr.String() < visible[j].Addr.String()
	})
	return visible, hidden
}

func btDisplayName(name, addr string) string {
	if s := strings.TrimSpace(name); s != "" {
		return s
	}
	return addr
}

func btBondKind(b bluetooth.Bond) string {
	if b.Classic() {
		return "Classic"
	}
	if b.SC {
		return "LE SC"
	}
	return "LE"
}

func btAdvBadge(adv *bluetooth.Adv) string {
	if adv.Classic {
		if n := bluetooth.ClassName(adv.Class); n != "" {
			return "Classic · " + n
		}
		return "Classic"
	}
	if adv.HID() {
		return "LE · HID"
	}
	return "LE"
}

func btSignalBars(rssi int8) string {
	switch {
	case rssi >= -55:
		return "▂▄▆█"
	case rssi >= -70:
		return "▂▄▆_"
	case rssi >= -85:
		return "▂▄__"
	default:
		return "▂___"
	}
}

func btCard(gtx layout.Context, bg, border color.NRGBA, w layout.Widget) layout.Dimensions {
	return widget.Border{Color: border, CornerRadius: unit.Dp(8), Width: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				rr := gtx.Dp(unit.Dp(8))
				defer gioclip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, rr).Push(gtx.Ops).Pop()
				paint.ColorOp{Color: bg}.Add(gtx.Ops)
				paint.PaintOp{}.Add(gtx.Ops)
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, w)
			}),
		)
	})
}

func btDot(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	d := gtx.Dp(unit.Dp(10))
	sz := image.Pt(d, d)
	defer gioclip.UniformRRect(image.Rectangle{Max: sz}, d/2).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

func btShiftColor(c color.NRGBA, delta int) color.NRGBA {
	clamp := func(v int) uint8 {
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v)
	}
	return color.NRGBA{
		R: clamp(int(c.R) + delta),
		G: clamp(int(c.G) + delta),
		B: clamp(int(c.B) + delta),
		A: 0xff,
	}
}

func btMixColor(a, b color.NRGBA, t float64) color.NRGBA {
	mix := func(x, y uint8) uint8 {
		return uint8(float64(x)*t + float64(y)*(1-t) + 0.5)
	}
	return color.NRGBA{
		R: mix(a.R, b.R),
		G: mix(a.G, b.G),
		B: mix(a.B, b.B),
		A: 0xff,
	}
}
