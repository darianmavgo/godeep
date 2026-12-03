package bluetooth

import (
	"context"
	"encoding/binary"
	"errors"
)

// Characteristic is a GATT characteristic found by discovery.
type Characteristic struct {
	Decl   uint16 // declaration handle
	Value  uint16 // value handle
	End    uint16 // last handle of its descriptors
	Props  byte
	UUID16 uint16 // 0 for 128-bit UUIDs
}

// Descriptor is a characteristic descriptor.
type Descriptor struct {
	Handle uint16
	UUID16 uint16
}

// Service is a primary service's handle range.
type Service struct{ Start, End uint16 }

// FindServices finds the primary services with a 16-bit UUID.
func (c *Conn) FindServices(ctx context.Context, uuid uint16) ([]Service, error) {
	var out []Service
	start := uint16(1)
	for {
		req := []byte{attFindByTypeReq, byte(start), byte(start >> 8), 0xff, 0xff, 0x00, 0x28, byte(uuid), byte(uuid >> 8)}
		rsp, err := c.request(ctx, req)
		if nf := (*ATTError)(nil); errors.As(err, &nf) && nf.NotFound() {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		if len(rsp) < 4 {
			return out, nil
		}
		var last uint16
		for i := 0; i+4 <= len(rsp); i += 4 {
			s := Service{binary.LittleEndian.Uint16(rsp[i:]), binary.LittleEndian.Uint16(rsp[i+2:])}
			out = append(out, s)
			last = s.End
		}
		if last == 0xffff || last < start {
			return out, nil
		}
		start = last + 1
	}
}

// Characteristics discovers the characteristics in a service.
func (c *Conn) Characteristics(ctx context.Context, s Service) ([]Characteristic, error) {
	var out []Characteristic
	start := s.Start
	for start <= s.End && start != 0 {
		req := []byte{attReadByTypeReq, byte(start), byte(start >> 8), byte(s.End), byte(s.End >> 8), 0x03, 0x28}
		rsp, err := c.request(ctx, req)
		if nf := (*ATTError)(nil); errors.As(err, &nf) && nf.NotFound() {
			break
		}
		if err != nil {
			return out, err
		}
		if len(rsp) < 1 || rsp[0] < 7 {
			break
		}
		n := int(rsp[0])
		var last uint16
		for i := 1; i+n <= len(rsp); i += n {
			e := rsp[i : i+n]
			ch := Characteristic{
				Decl:  binary.LittleEndian.Uint16(e),
				Props: e[2],
				Value: binary.LittleEndian.Uint16(e[3:]),
			}
			if n == 7 {
				ch.UUID16 = binary.LittleEndian.Uint16(e[5:])
			}
			out = append(out, ch)
			last = ch.Decl
		}
		if last < start {
			break
		}
		start = last + 1
	}
	for i := range out {
		out[i].End = s.End
		if i+1 < len(out) {
			out[i].End = out[i+1].Decl - 1
		}
	}
	return out, nil
}

// Descriptors finds a characteristic's descriptors (16-bit UUIDs only).
func (c *Conn) Descriptors(ctx context.Context, ch Characteristic) ([]Descriptor, error) {
	var out []Descriptor
	start := ch.Value + 1
	for start <= ch.End && start != 0 {
		req := []byte{attFindInfoReq, byte(start), byte(start >> 8), byte(ch.End), byte(ch.End >> 8)}
		rsp, err := c.request(ctx, req)
		if nf := (*ATTError)(nil); errors.As(err, &nf) && nf.NotFound() {
			break
		}
		if err != nil {
			return out, err
		}
		if len(rsp) < 1 {
			break
		}
		n := 4
		if rsp[0] == 2 {
			n = 18
		}
		var last uint16
		for i := 1; i+n <= len(rsp); i += n {
			d := Descriptor{Handle: binary.LittleEndian.Uint16(rsp[i:])}
			if n == 4 {
				d.UUID16 = binary.LittleEndian.Uint16(rsp[i+2:])
			}
			out = append(out, d)
			last = d.Handle
		}
		if last < start {
			break
		}
		start = last + 1
	}
	return out, nil
}
