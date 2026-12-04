package bluetooth

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// An SDP client, just enough to read a classic HID device's report
// descriptor (its HIDDescriptorList attribute). SDP is big-endian.

const (
	sdpErrorRsp          = 0x01
	sdpSearchAttrReq     = 0x06
	sdpSearchAttrRsp     = 0x07
	uuidHIDP             = 0x1124 // the HID profile's service class
	attrHIDDescriptorLst = 0x0206
)

// Data element types.
const (
	deNil  = 0
	deUint = 1
	deInt  = 2
	deUUID = 3
	deText = 4
	deBool = 5
	deSeq  = 6
	deAlt  = 7
	deURL  = 8
)

// dataElement is one parsed SDP data element.
type dataElement struct {
	Type  byte
	Value []byte        // the raw value (not for sequences)
	Items []dataElement // for sequences and alternatives
}

// Uint is an unsigned integer element's value.
func (d dataElement) Uint() uint64 {
	var v uint64
	for _, b := range d.Value {
		v = v<<8 | uint64(b)
	}
	return v
}

// parseDataElement reads one element from b and returns the rest.
func parseDataElement(b []byte) (dataElement, []byte, error) {
	return parseDE(b, 0)
}

func parseDE(b []byte, depth int) (dataElement, []byte, error) {
	if depth > 16 {
		return dataElement{}, nil, errors.New("sdp: elements nested too deep")
	}
	if len(b) < 1 {
		return dataElement{}, nil, errors.New("sdp: truncated element")
	}
	typ, sizeIdx := b[0]>>3, b[0]&7
	b = b[1:]
	var n int
	switch {
	case typ == deNil:
		n = 0
	case sizeIdx <= 4:
		n = 1 << sizeIdx
	case sizeIdx == 5:
		if len(b) < 1 {
			return dataElement{}, nil, errors.New("sdp: truncated length")
		}
		n, b = int(b[0]), b[1:]
	case sizeIdx == 6:
		if len(b) < 2 {
			return dataElement{}, nil, errors.New("sdp: truncated length")
		}
		n, b = int(binary.BigEndian.Uint16(b)), b[2:]
	case sizeIdx == 7:
		if len(b) < 4 {
			return dataElement{}, nil, errors.New("sdp: truncated length")
		}
		v := binary.BigEndian.Uint32(b)
		if v > 1<<20 {
			return dataElement{}, nil, errors.New("sdp: element too large")
		}
		n, b = int(v), b[4:]
	}
	if len(b) < n {
		return dataElement{}, nil, fmt.Errorf("sdp: element wants %d bytes, %d left", n, len(b))
	}
	d := dataElement{Type: typ}
	body, rest := b[:n], b[n:]
	if typ == deSeq || typ == deAlt {
		for len(body) > 0 {
			it, r, err := parseDE(body, depth+1)
			if err != nil {
				return dataElement{}, nil, err
			}
			d.Items = append(d.Items, it)
			body = r
		}
	} else {
		d.Value = body
	}
	return d, rest, nil
}

// hidDescriptorFromRecords finds the first report descriptor in a
// ServiceSearchAttribute response's attribute lists: a sequence of
// records, each a sequence of (attribute ID, value) pairs; the
// HIDDescriptorList is a sequence of (class descriptor type, bytes)
// sequences, and type 0x22 is a report descriptor.
func hidDescriptorFromRecords(lists []byte) ([]byte, error) {
	top, _, err := parseDataElement(lists)
	if err != nil {
		return nil, err
	}
	if top.Type != deSeq {
		return nil, errors.New("sdp: attribute lists aren't a sequence")
	}
	for _, rec := range top.Items {
		if rec.Type != deSeq {
			continue
		}
		for i := 0; i+1 < len(rec.Items); i += 2 {
			id, val := rec.Items[i], rec.Items[i+1]
			if id.Type != deUint || id.Uint() != attrHIDDescriptorLst || val.Type != deSeq {
				continue
			}
			for _, cd := range val.Items {
				if cd.Type != deSeq || len(cd.Items) < 2 {
					continue
				}
				if cd.Items[0].Type == deUint && cd.Items[0].Uint() == 0x22 && cd.Items[1].Type == deText {
					return cd.Items[1].Value, nil
				}
			}
		}
	}
	return nil, errors.New("sdp: no HID report descriptor (is it an HID device?)")
}

// sdpSearchAttrRequest is a ServiceSearchAttributeRequest for every
// attribute of the records with service class uuid16.
func sdpSearchAttrRequest(tid uint16, uuid16 uint16, cont []byte) []byte {
	params := []byte{
		0x35, 0x03, 0x19, byte(uuid16 >> 8), byte(uuid16), // pattern: (UUID16)
		0x10, 0x00, // up to 4096 attribute bytes per response
		0x35, 0x05, 0x0a, 0x00, 0x00, 0xff, 0xff, // attributes 0x0000-0xffff
		byte(len(cont)),
	}
	params = append(params, cont...)
	p := []byte{sdpSearchAttrReq, byte(tid >> 8), byte(tid), byte(len(params) >> 8), byte(len(params))}
	return append(p, params...)
}

// parseSearchAttrResponse returns one response's attribute bytes and
// continuation state.
func parseSearchAttrResponse(tid uint16, p []byte) (lists, cont []byte, err error) {
	if len(p) < 5 {
		return nil, nil, errors.New("sdp: short response")
	}
	if binary.BigEndian.Uint16(p[1:]) != tid {
		return nil, nil, errors.New("sdp: response to another transaction")
	}
	if p[0] == sdpErrorRsp {
		code := uint16(0)
		if len(p) >= 7 {
			code = binary.BigEndian.Uint16(p[5:])
		}
		return nil, nil, fmt.Errorf("sdp: error %#x", code)
	}
	if p[0] != sdpSearchAttrRsp || len(p) < 7 {
		return nil, nil, fmt.Errorf("sdp: unexpected PDU %#x", p[0])
	}
	plen := int(binary.BigEndian.Uint16(p[3:]))
	body := p[5:]
	if len(body) < plen || plen < 3 {
		return nil, nil, errors.New("sdp: truncated response")
	}
	body = body[:plen]
	n := int(binary.BigEndian.Uint16(body))
	if len(body) < 2+n+1 {
		return nil, nil, errors.New("sdp: truncated attribute lists")
	}
	lists = body[2 : 2+n]
	cl := int(body[2+n])
	if cl > 16 || len(body) < 3+n+cl {
		return nil, nil, errors.New("sdp: bad continuation state")
	}
	return lists, body[3+n : 3+n+cl], nil
}

// sdpHIDDescriptor asks the peer's SDP server for its HID report
// descriptor.
func (c *Conn) sdpHIDDescriptor(ctx context.Context) ([]byte, error) {
	ch, err := c.OpenChan(ctx, psmSDP, nil)
	if err != nil {
		return nil, err
	}
	defer ch.Close(ctx)
	var all, cont []byte
	for tid := uint16(1); ; tid++ {
		if tid > 64 {
			return nil, errors.New("sdp: too many continuations")
		}
		if err := ch.Send(ctx, sdpSearchAttrRequest(tid, uuidHIDP, cont)); err != nil {
			return nil, err
		}
		p, err := ch.Recv(ctx, 10*time.Second)
		if err != nil {
			return nil, fmt.Errorf("sdp: %w", err)
		}
		lists, next, err := parseSearchAttrResponse(tid, p)
		if err != nil {
			return nil, err
		}
		all = append(all, lists...)
		if len(next) == 0 {
			break
		}
		cont = next
	}
	return hidDescriptorFromRecords(all)
}
