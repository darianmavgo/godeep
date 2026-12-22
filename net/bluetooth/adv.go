package bluetooth

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Adv is what a device advertised during a scan.
type Adv struct {
	Addr        Addr
	Name        string
	Appearance  uint16
	Services    []uint16 // 16-bit service UUIDs
	RSSI        int8
	Connectable bool
	Seen        time.Time
	Bonded      string // the bond's identity address when this is a bonded device ("" none)
	Classic     bool   // found by a BR/EDR inquiry, not LE advertising
	Class       uint32 // BR/EDR class of device
	psrm        byte   // BR/EDR page scan repetition mode
	clock       uint16 // BR/EDR clock offset
}

// HID reports whether the device offers HID over GATT or looks like one.
func (a *Adv) HID() bool {
	if a.Classic {
		return a.Class>>8&0x1f == 0x05 // peripheral
	}
	for _, u := range a.Services {
		if u == uuidHIDService {
			return true
		}
	}
	return a.Appearance>>6 == 0x0f // the HID appearance category
}

func (a *Adv) String() string {
	typ := a.Addr.TypeName()
	if a.Classic {
		typ = "BR/EDR"
	}
	s := fmt.Sprintf("%s %-6s %4d dBm", a.Addr, typ, a.RSSI)
	if a.Name != "" {
		s += "  " + a.Name
	}
	if n := ClassName(a.Class); a.Classic && n != "" {
		s += "  (" + n + ")"
	} else if a.HID() {
		s += "  (HID)"
	}
	if !a.Connectable {
		s += "  (not connectable)"
	}
	if a.Bonded != "" {
		s += "  (bonded"
		if a.Bonded != a.Addr.String() {
			s += " as " + a.Bonded
		}
		s += ")"
	}
	return s
}

// parseAD merges one advertising data or scan response payload into a.
func parseAD(a *Adv, data []byte) {
	for len(data) >= 2 {
		n := int(data[0])
		if n == 0 || len(data) < 1+n {
			return
		}
		typ, v := data[1], data[2:1+n]
		switch typ {
		case 0x02, 0x03: // incomplete/complete list of 16-bit UUIDs
			for i := 0; i+2 <= len(v); i += 2 {
				u := binary.LittleEndian.Uint16(v[i:])
				if !hasUUID(a.Services, u) {
					a.Services = append(a.Services, u)
				}
			}
		case 0x08: // shortened local name
			if a.Name == "" {
				a.Name = cleanName(v)
			}
		case 0x09: // complete local name
			a.Name = cleanName(v)
		case 0x19: // appearance
			if len(v) >= 2 {
				a.Appearance = binary.LittleEndian.Uint16(v)
			}
		}
		data = data[1+n:]
	}
}

func hasUUID(us []uint16, u uint16) bool {
	for _, x := range us {
		if x == u {
			return true
		}
	}
	return false
}

// advReports records LE Advertising Report events while a scan runs. It
// runs on the reader.
func (h *Host) advReports(p []byte) {
	if len(p) < 1 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.scanning == 0 {
		return
	}
	n := int(p[0])
	p = p[1:]
	changed := false
	for i := 0; i < n && len(p) >= 9; i++ {
		evType, addrType := p[0], p[1]
		var addr Addr
		copy(addr.B[:], p[2:8])
		addr.Random = addrType&1 == 1
		dl := int(p[8])
		if len(p) < 9+dl+1 {
			break
		}
		data, rssi := p[9:9+dl], int8(p[9+dl])
		p = p[10+dl:]
		a := h.adv[addr]
		if a == nil {
			a = &Adv{Addr: addr}
			h.adv[addr] = a
		}
		a.RSSI, a.Seen = rssi, time.Now()
		if a.Bonded == "" {
			a.Bonded = h.identityLocked(addr)
		}
		if evType <= 0x01 { // ADV_IND, ADV_DIRECT_IND
			a.Connectable = true
		}
		parseAD(a, data)
		changed = true
	}
	if changed {
		h.advChangedLocked()
	}
}

// identityLocked is the identity address of the bond addr belongs to: the
// bond's own address, or one whose IRK resolves addr (a resolvable private
// address: random, top bits 01). "" if none. h.mu held.
func (h *Host) identityLocked(addr Addr) string {
	rpa := addr.Random && addr.B[5]>>6 == 1
	for id, b := range h.bonds {
		if id.B == addr.B {
			return id.String()
		}
		if !rpa || b.IRK == "" {
			continue
		}
		if irk, err := hex.DecodeString(b.IRK); err == nil && len(irk) == 16 && resolves([16]byte(irk), addr) {
			return id.String()
		}
	}
	return ""
}

// resolves reports whether irk generated the resolvable private address a.
func resolves(irk [16]byte, a Addr) bool {
	return ah(irk, [3]byte{a.B[3], a.B[4], a.B[5]}) == [3]byte{a.B[0], a.B[1], a.B[2]}
}

// Scan scans actively for d and returns what advertised, strongest first.
func (h *Host) Scan(ctx context.Context, d time.Duration) ([]*Adv, error) {
	return h.ScanStream(ctx, d, nil)
}

// ScanStream scans actively for d and calls onUpdate whenever devices
// advertise or respond to inquiry, returning the final list strongest first.
func (h *Host) ScanStream(ctx context.Context, d time.Duration, onUpdate func([]*Adv)) ([]*Adv, error) {
	if h.isOff() {
		return nil, ErrOff
	}
	h.mu.Lock()
	h.scanning++
	first := h.scanning == 1
	if first {
		h.adv = map[Addr]*Adv{}
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.scanning--
		h.mu.Unlock()
	}()
	if first {
		// Pause autoconnect's LE Create Connection while active scanning is
		// enabled: Broadcom controllers (BCM4387) reject resolving-list edits
		// and can collide between OpLECreateConn and OpLESetScanEnable.
		release := h.holdKeeper()
		defer release()

		p := make([]byte, 7)
		p[0] = 1                                   // active: ask for scan responses (names)
		binary.LittleEndian.PutUint16(p[1:], 0x60) // interval 60 ms
		binary.LittleEndian.PutUint16(p[3:], 0x30) // window 30 ms
		// own address public, accept all
		if _, err := h.Command(ctx, OpLESetScanParams, p); err != nil {
			return nil, err
		}
		if _, err := h.Command(ctx, OpLESetScanEnable, []byte{1, 0}); err != nil {
			return nil, err
		}
		defer func() {
			cctx, cancel := h.background()
			defer cancel()
			h.Command(cctx, OpLESetScanEnable, []byte{0, 0})
		}()
	}
	h.mu.Lock()
	classic := h.classic
	h.mu.Unlock()
	inq := make(chan error, 1)
	if classic && first {
		ictx, cancel := context.WithTimeout(ctx, d)
		defer cancel()
		if !h.cfg.Go(func(context.Context) { inq <- h.scanClassic(ictx, d) }) {
			inq <- nil
		}
	} else {
		inq <- nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	if onUpdate == nil {
		select {
		case <-t.C:
		case <-ctx.Done():
		}
	} else {
		var lastEmit time.Time
		const minInterval = 80 * time.Millisecond
		var flush *time.Timer
		var flushC <-chan time.Time
		defer func() {
			if flush != nil {
				flush.Stop()
			}
		}()
		for done := false; !done; {
			ch := h.AdvNotify()
			select {
			case <-ch:
				if wait := minInterval - time.Since(lastEmit); wait <= 0 {
					onUpdate(h.LastScan())
					lastEmit = time.Now()
					if flush != nil {
						flush.Stop()
						flushC = nil
					}
				} else if flushC == nil {
					if flush == nil {
						flush = time.NewTimer(wait)
					} else {
						flush.Reset(wait)
					}
					flushC = flush.C
				}
			case <-flushC:
				flushC = nil
				onUpdate(h.LastScan())
				lastEmit = time.Now()
			case <-t.C:
				done = true
			case <-ctx.Done():
				done = true
			}
		}
	}
	if err := <-inq; err != nil {
		h.cfg.Logf("bluetooth: inquiry: %v", err)
	}
	out := h.LastScan()
	if onUpdate != nil {
		onUpdate(out)
	}
	return out, ctx.Err()
}

// LastScan is what the last scan found, strongest first (pair uses it to tell
// classic devices from LE ones).
func (h *Host) LastScan() []*Adv {
	h.mu.Lock()
	var out []*Adv
	for _, a := range h.adv {
		c := *a
		out = append(out, &c)
	}
	h.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].RSSI > out[j].RSSI })
	return out
}

// cleanName drops the NUL and space padding some devices advertise.
func cleanName(v []byte) string {
	return strings.TrimRight(strings.ToValidUTF8(string(v), ""), "\x00 ")
}
