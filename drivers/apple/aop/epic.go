package aop

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"godeep/drivers/apple/asc"
)

var le = binary.LittleEndian

const epicHeader = 40

// EPIC: the messages in the rings.
const (
	catReport = 0x00
	catNotify = 0x10
	catReply  = 0x20

	subGetProperty = 0x0a
	subSetProperty = 0x04
	subAnnounce    = 0xc0 // report: a service, on its channel
	subHIDReport   = 0xc4 // report: a sensor's data
	subGyroReport  = 0xc1
	subAccelReport = 0xc2
	subRetcode     = 0x84
	subString      = 0x8a
	subRetPayload  = 0xa0
)

type epic struct {
	seq, subtype, tag uint16
	category          uint8
	data              []byte
}

// encode is the message as godeep sends it (EPIC version 2).
func (e epic) encode() []byte {
	b := make([]byte, epicHeader+len(e.data))
	b[0] = 2
	le.PutUint16(b[1:], e.seq)
	le.PutUint32(b[16:], uint32(len(e.data)))
	b[20], b[21] = 2, e.category
	le.PutUint16(b[22:], e.subtype)
	le.PutUint16(b[24:], e.tag)
	copy(b[epicHeader:], e.data)
	return b
}

func decodeEPIC(b []byte) (epic, error) {
	if len(b) < epicHeader {
		return epic{}, fmt.Errorf("aop: EPIC message of %d bytes", len(b))
	}
	return epic{seq: le.Uint16(b[1:]), category: b[21], subtype: le.Uint16(b[22:]), tag: le.Uint16(b[24:]), data: b[epicHeader:]}, nil
}

// decodeAnnounce is a service's name and channel.
func decodeAnnounce(d []byte) (name string, channel uint32, err error) {
	if len(d) < 36 {
		return "", 0, fmt.Errorf("aop: service announcement of %d bytes", len(d))
	}
	n, _, _ := bytes.Cut(d[:20], []byte{0})
	return string(n), le.Uint32(d[32:]), nil
}

func fourcc(s string) uint32 { return asc.FourCC(s) }
