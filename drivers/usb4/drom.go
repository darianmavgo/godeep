package usb4

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"strings"
)

// The DROM: a router's description of itself (UID, vendor, model, names,
// lane adapters). Apple Silicon hosts get theirs from the device tree
// ("apple,thunderbolt-drom" on the NHI node), not from an EEPROM
// (eeprom.c tb_drom_host_read).

const (
	dromDataStart  = 13
	dromHeaderTB   = 22 // revision 1 (Thunderbolt) header
	dromHeaderUSB4 = 16 // revision 3
)

// DROM is a parsed DROM.
type DROM struct {
	UID            uint64
	Revision       uint8
	Vendor, Model  uint16 // revision 1 only
	ModelRev       uint8
	VendorName     string // generic entry 1
	ModelName      string // generic entry 2
	Ports          []DROMPort
	DataCRCMatches bool // Linux warns and continues when it doesn't
}

// DROMPort is one lane adapter entry.
type DROMPort struct {
	Index    uint8
	Disabled bool
	LinkNr   uint8
	DualLink uint8 // the other lane's port (0: none)
}

// tbCRC8 is the DROM UID checksum (eeprom.c tb_crc8).
func tbCRC8(b []byte) uint8 {
	v := uint8(0xff)
	for _, x := range b {
		v ^= x
		for j := 0; j < 8; j++ {
			if v&0x80 != 0 {
				v = v<<1 ^ 7
			} else {
				v <<= 1
			}
		}
	}
	return v
}

// ParseDROM parses a DROM image (tb_drom_parse): checks the size, the
// UID's CRC8 (revision 1), records whether the data CRC32C matches, and
// walks the entries.
func ParseDROM(b []byte) (DROM, error) {
	var d DROM
	if len(b) < dromHeaderUSB4 {
		return d, fmt.Errorf("usb4: DROM of %d bytes", len(b))
	}
	dataLen := int(binary.LittleEndian.Uint16(b[14:]) & 0xfff)
	size := dataLen + dromDataStart
	if size > len(b) {
		return d, fmt.Errorf("usb4: DROM says %d bytes, have %d", size, len(b))
	}
	b = b[:size]
	d.Revision = b[13]
	d.UID = binary.LittleEndian.Uint64(b[1:])
	d.DataCRCMatches = binary.LittleEndian.Uint32(b[9:]) == crc32.Checksum(b[dromDataStart:], castagnoli)
	hdr := dromHeaderTB
	if d.Revision == 3 {
		hdr = dromHeaderUSB4
	} else {
		if size < dromHeaderTB {
			return d, fmt.Errorf("usb4: DROM of %d bytes, shorter than its header", size)
		}
		if c := tbCRC8(b[1:9]); c != b[0] {
			return d, fmt.Errorf("usb4: DROM UID CRC8 %#x, want %#x", c, b[0])
		}
		d.Vendor = binary.LittleEndian.Uint16(b[16:])
		d.Model = binary.LittleEndian.Uint16(b[18:])
		d.ModelRev = b[20]
	}
	for pos := hdr; pos < size; {
		n := int(b[pos])
		if pos+1 == size || n == 0 || pos+n > size {
			return d, errors.New("usb4: DROM entry runs past the end")
		}
		e := b[pos : pos+n]
		index, disabled, isPort := e[1]&0x3f, e[1]&0x40 != 0, e[1]&0x80 != 0
		if isPort {
			p := DROMPort{Index: index, Disabled: disabled}
			if n >= 4 {
				p.LinkNr = e[2] >> 4 & 1
				if e[2]&0x80 != 0 {
					p.DualLink = e[3] & 0x3f
				}
			}
			d.Ports = append(d.Ports, p)
		} else {
			s := strings.TrimRight(string(e[2:]), "\x00")
			switch index {
			case 1:
				d.VendorName = s
			case 2:
				d.ModelName = s
			}
		}
		pos += n
	}
	return d, nil
}

// DROMFromCells turns the device tree's apple,thunderbolt-drom property
// (bytes, which a cell reader returns as big-endian u32s) back into bytes.
func DROMFromCells(cells []uint32) []byte {
	b := make([]byte, 4*len(cells))
	for i, c := range cells {
		binary.BigEndian.PutUint32(b[4*i:], c)
	}
	return b
}
