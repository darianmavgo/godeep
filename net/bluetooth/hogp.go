package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/drivers/usb"
	"godeep/kernel/input"
)

// GATT UUIDs for HID over GATT (HOGP 1.0).
const (
	uuidHIDService  = 0x1812
	uuidReportMap   = 0x2a4b
	uuidReport      = 0x2a4d
	uuidCCCD        = 0x2902
	uuidReportRef   = 0x2908
	reportTypeInput = 1
	propNotify      = 0x10
)

// hidSource is a Bluetooth HID device as an input source. It outlives
// connections, so inputd's subscription survives the mouse sleeping.
type hidSource struct {
	input.Broadcaster
	name string
}

func (h *Host) source(peer Addr, name string) *hidSource {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.mice[peer]
	if s == nil {
		s = &hidSource{name: name}
		s.Kind = "mouse"
		h.mice[peer] = s
	}
	return s
}

// setupHID finds the peer's HID service, reads its report map, turns on
// its input reports and routes them, decoded, to the peer's input source.
// The link must be encrypted (HOGP requires it).
func (h *Host) setupHID(ctx context.Context, c *Conn, name string) error {
	svcs, err := c.FindServices(ctx, uuidHIDService)
	if err != nil {
		return fmt.Errorf("HID service: %w", err)
	}
	if len(svcs) == 0 {
		return errors.New("no HID service")
	}
	ids := map[uint16]byte{} // input report value handle -> report ID
	var desc *usb.ReportDesc
	for _, s := range svcs {
		chars, err := c.Characteristics(ctx, s)
		if err != nil {
			return fmt.Errorf("HID characteristics: %w", err)
		}
		for _, ch := range chars {
			switch ch.UUID16 {
			case uuidReportMap:
				if desc != nil {
					continue
				}
				m, err := c.Read(ctx, ch.Value)
				if err != nil {
					return fmt.Errorf("report map: %w", err)
				}
				if desc, err = usb.ParseReportDesc(m); err != nil {
					return fmt.Errorf("report map (%d bytes): %w", len(m), err)
				}
			case uuidReport:
				if ch.Props&propNotify == 0 {
					continue
				}
				ds, err := c.Descriptors(ctx, ch)
				if err != nil {
					return err
				}
				id, input, cccd := byte(0), false, uint16(0)
				for _, d := range ds {
					switch d.UUID16 {
					case uuidReportRef:
						if v, err := c.Read(ctx, d.Handle); err == nil && len(v) >= 2 {
							id, input = v[0], v[1] == reportTypeInput
						}
					case uuidCCCD:
						cccd = d.Handle
					}
				}
				if !input || cccd == 0 {
					continue
				}
				if err := c.Write(ctx, cccd, []byte{1, 0}); err != nil {
					return fmt.Errorf("report %d notifications: %w", id, err)
				}
				ids[ch.Value] = id
			}
		}
	}
	if desc == nil {
		return errors.New("no report map")
	}
	if len(ids) == 0 {
		return errors.New("no input reports")
	}
	src := h.source(c.Peer, name)
	if k := desc.Kind(); k != "" && !hasRelativeXY(desc) {
		src.Kind = k
	}
	dev := &usb.HIDDevice{Desc: desc, Events: &src.Broadcaster}
	withID := desc.HasReportIDs()
	c.OnNotify(func(handle uint16, value []byte) {
		id, ok := ids[handle]
		if !ok {
			return
		}
		r := value
		if withID {
			r = append([]byte{id}, value...)
		}
		dev.Report(r, time.Now())
	})
	c.mu.Lock()
	c.hid = fmt.Sprintf("HID %s, %d input reports", src.Kind, len(ids))
	c.mu.Unlock()
	return nil
}

func hasRelativeXY(d *usb.ReportDesc) bool {
	for _, f := range d.Fields {
		if f.Relative && f.Page == 0x01 {
			for _, u := range f.Usages {
				if u == 0x30 {
					return true
				}
			}
		}
	}
	return false
}
