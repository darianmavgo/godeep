package bluetooth

import (
	"context"
	"encoding/binary"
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
}

// HID reports whether the device offers HID over GATT or looks like one.
func (a *Adv) HID() bool {
	for _, u := range a.Services {
		if u == uuidHIDService {
			return true
		}
	}
	return a.Appearance>>6 == 0x0f // the HID appearance category
}

func (a *Adv) String() string {
	s := fmt.Sprintf("%s %-6s %4d dBm", a.Addr, a.Addr.TypeName(), a.RSSI)
	if a.Name != "" {
		s += "  " + a.Name
	}
	if a.HID() {
		s += "  (HID)"
	}
	if !a.Connectable {
		s += "  (not connectable)"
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
	for i := 0; i < n && len(p) >= 9; i++ {
		evType, addrType := p[0], p[1]
		var addr Addr
		copy(addr.B[:], p[2:8])
		addr.Random = addrType&1 == 1
		dl := int(p[8])
		if len(p) < 9+dl+1 {
			return
		}
		data, rssi := p[9:9+dl], int8(p[9+dl])
		p = p[10+dl:]
		a := h.adv[addr]
		if a == nil {
			a = &Adv{Addr: addr}
			h.adv[addr] = a
		}
		a.RSSI, a.Seen = rssi, time.Now()
		if evType <= 0x01 { // ADV_IND, ADV_DIRECT_IND
			a.Connectable = true
		}
		parseAD(a, data)
	}
}

// Scan scans actively for d and returns what advertised, strongest first.
func (h *Host) Scan(ctx context.Context, d time.Duration) ([]*Adv, error) {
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
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
	h.mu.Lock()
	var out []*Adv
	for _, a := range h.adv {
		c := *a
		out = append(out, &c)
	}
	h.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].RSSI > out[j].RSSI })
	return out, ctx.Err()
}

// cleanName drops the NUL and space padding some devices advertise.
func cleanName(v []byte) string {
	return strings.TrimRight(strings.ToValidUTF8(string(v), ""), "\x00 ")
}
