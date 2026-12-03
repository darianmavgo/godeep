package dwc3

import (
	"encoding/binary"
)

// USB CDC NCM 1.0 support for DWC3 device mode (Windows 11 UsbNcm.sys,
// macOS, and Linux all ship inbox CDC-NCM drivers, whereas Windows does not
// include a CDC-ECM driver).

const (
	nth16Sig = 0x484d434e // "NCMH"
	ndp16Sig = 0x304d434e // "NCM0"

	nth16Len   = 12
	ndp16Len   = 16 // 8-byte header + 1 datagram entry (4B) + 1 zero terminator (4B)
	ntb16Hdr   = nth16Len + ndp16Len
	ntbMaxSize = 2048

	// CDC-NCM class-specific requests (USB CDC NCM 1.0 §6.2).
	reqSetMulticast    = 0x40
	reqGetNTBParams    = 0x80
	reqGetNetAddress   = 0x81
	reqSetNetAddress   = 0x82
	reqGetNTBFormat    = 0x83
	reqSetNTBFormat    = 0x84
	reqGetNTBInputSize = 0x85
	reqSetNTBInputSize = 0x86
	reqGetMaxDatagram  = 0x87
	reqSetMaxDatagram  = 0x88
	reqGetCRCMode      = 0x89
	reqSetCRCMode      = 0x8a
)

// Device descriptor for CDC-NCM: Miscellaneous / IAD class (0xef/0x02/0x01),
// required by Windows 11 UsbNcm.sys to match the Interface Association Descriptor.
var ncmDeviceDesc = []byte{
	18, 1,
	0x00, 0x02, // USB 2.0
	0xef, 0x02, 0x01, // Miscellaneous / Common / IAD
	64,         // bMaxPacketSize0
	0x09, 0x12, // idVendor 0x1209 (pid.codes)
	0x02, 0x00, // idProduct 0x0002 (distinct from ECM 0x0001)
	0x00, 0x01, // bcdDevice 1.00
	1, 2, 0, // iManufacturer, iProduct, iSerialNumber
	1, // bNumConfigurations
}

var ncmQualifierDesc = []byte{10, 6, 0x00, 0x02, 0xef, 0x02, 0x01, 64, 1, 0}

func ncmConfigDesc() []byte {
	b := []byte{
		9, 2, 0, 0, 2, 1, 0, 0xc0, 0, // config: 2 interfaces, self-powered
		8, 0x0b, 0, 2, 0x02, 0x0d, 0x00, 0, // IAD: interfaces 0..1, CDC NCM
		9, 4, 0, 0, 1, 0x02, 0x0d, 0x00, 0, // comm interface: CDC NCM (subclass 0x0d)
		5, 0x24, 0x00, 0x10, 0x01, // CDC Header v1.10
		5, 0x24, 0x06, 0, 1, // CDC Union: control 0, data 1
		13, 0x24, 0x0f, 3, 0, 0, 0, 0, 0xea, 0x05, 0, 0, 0, // Ethernet: MAC str 3, max seg 1514
		6, 0x24, 0x1a, 0x00, 0x01, 0x00, // NCM Functional Descriptor v1.00
		7, 5, 0x81, 3, 64, 0, 9, // interrupt IN 64B (so 16B SPEED_CHANGE and 8B NETWORK_CONNECTION are short packets)
		9, 4, 1, 0, 0, 0x0a, 0x00, 0x01, 0, // data interface alt 0: NTB protocol 0x01, no EPs
		9, 4, 1, 1, 2, 0x0a, 0x00, 0x01, 0, // data interface alt 1: bulk IN and OUT
		7, 5, 0x82, 2, 0x00, 0x02, 0, // bulk IN 512
		7, 5, 0x02, 2, 0x00, 0x02, 0, // bulk OUT 512
	}
	binary.LittleEndian.PutUint16(b[2:], uint16(len(b)))
	return b
}

// ncmNTBParameters returns the 28-byte NTB_PARAMETERS structure (CDC NCM 1.0 Table 6-3).
func ncmNTBParameters() []byte {
	b := make([]byte, 28)
	binary.LittleEndian.PutUint16(b[0:], 28)          // wLength
	binary.LittleEndian.PutUint16(b[2:], 0x0001)      // bmNtbFormatsSupported: NTB-16
	binary.LittleEndian.PutUint32(b[4:], ntbMaxSize)  // dwNtbInMaxSize
	binary.LittleEndian.PutUint16(b[8:], 4)           // wNdpInDivisor
	binary.LittleEndian.PutUint16(b[10:], 0)          // wNdpInPayloadRemainder
	binary.LittleEndian.PutUint16(b[12:], 4)          // wNdpInAlignment
	binary.LittleEndian.PutUint32(b[16:], ntbMaxSize) // dwNtbOutMaxSize
	binary.LittleEndian.PutUint16(b[20:], 4)          // wNdpOutDivisor
	binary.LittleEndian.PutUint16(b[22:], 0)          // wNdpOutPayloadRemainder
	binary.LittleEndian.PutUint16(b[24:], 4)          // wNdpOutAlignment
	binary.LittleEndian.PutUint16(b[26:], 1)          // wNtbOutMaxDatagrams
	return b
}

// ncmNotifyConn builds a CDC NETWORK_CONNECTION notification (8 bytes).
func ncmNotifyConn(connected bool) []byte {
	var v byte
	if connected {
		v = 1
	}
	return []byte{0xa1, 0x00, v, 0x00, 0x00, 0x00, 0x00, 0x00}
}

// ncmNotifySpeed builds a CDC CONNECTION_SPEED_CHANGE notification (16 bytes).
func ncmNotifySpeed(bps uint32) []byte {
	b := make([]byte, 16)
	b[0], b[1], b[6] = 0xa1, 0x2a, 8
	binary.LittleEndian.PutUint32(b[8:], bps)
	binary.LittleEndian.PutUint32(b[12:], bps)
	return b
}

// packNTB16 wraps one Ethernet frame inside a 16-bit NCM Transfer Block (NTB-16).
// Returns total NTB length written into dst, or 0 if dst is too small.
func packNTB16(dst, frame []byte, seq uint16) int {
	total := ntb16Hdr + len(frame)
	if len(frame) == 0 || total > len(dst) || total > 0xffff {
		return 0
	}
	// NTH16 (12 bytes).
	binary.LittleEndian.PutUint32(dst[0:], nth16Sig)
	binary.LittleEndian.PutUint16(dst[4:], nth16Len)
	binary.LittleEndian.PutUint16(dst[6:], seq)
	binary.LittleEndian.PutUint16(dst[8:], uint16(total))
	binary.LittleEndian.PutUint16(dst[10:], nth16Len) // wNdpIndex = 12

	// NDP16 (16 bytes at offset 12).
	ndp := dst[nth16Len:]
	binary.LittleEndian.PutUint32(ndp[0:], ndp16Sig)
	binary.LittleEndian.PutUint16(ndp[4:], ndp16Len)
	binary.LittleEndian.PutUint16(ndp[6:], 0) // wNextNdpIndex
	binary.LittleEndian.PutUint16(ndp[8:], ntb16Hdr)
	binary.LittleEndian.PutUint16(ndp[10:], uint16(len(frame)))
	binary.LittleEndian.PutUint16(ndp[12:], 0)
	binary.LittleEndian.PutUint16(ndp[14:], 0)

	copy(dst[ntb16Hdr:], frame)
	return total
}

// unpackNTB16 extracts all valid Ethernet frames from a received NTB-16 buffer.
func unpackNTB16(ntb []byte) [][]byte {
	if len(ntb) < nth16Len {
		return nil
	}
	if binary.LittleEndian.Uint32(ntb[0:]) != nth16Sig {
		return nil
	}
	if binary.LittleEndian.Uint16(ntb[4:]) != nth16Len {
		return nil
	}
	blockLen := int(binary.LittleEndian.Uint16(ntb[8:]))
	if blockLen == 0 || blockLen > len(ntb) {
		blockLen = len(ntb)
	}
	ndpIdx := int(binary.LittleEndian.Uint16(ntb[10:]))
	var frames [][]byte
	for hops := 0; ndpIdx >= nth16Len && ndpIdx+12 <= blockLen && hops < 16; hops++ {
		ndp := ntb[ndpIdx:blockLen]
		if binary.LittleEndian.Uint32(ndp[0:]) != ndp16Sig {
			break
		}
		ndpLen := int(binary.LittleEndian.Uint16(ndp[4:]))
		if ndpLen < 12 || ndpIdx+ndpLen > blockLen {
			break
		}
		nextIdx := int(binary.LittleEndian.Uint16(ndp[6:]))
		for off := 8; off+4 <= ndpLen; off += 4 {
			dIdx := int(binary.LittleEndian.Uint16(ndp[off:]))
			dLen := int(binary.LittleEndian.Uint16(ndp[off+2:]))
			if dIdx == 0 && dLen == 0 {
				break
			}
			if dIdx < nth16Len || dLen == 0 || dIdx+dLen > blockLen {
				continue
			}
			frames = append(frames, append([]byte(nil), ntb[dIdx:dIdx+dLen]...))
		}
		if nextIdx == 0 || nextIdx <= ndpIdx {
			break
		}
		ndpIdx = nextIdx
	}
	return frames
}
