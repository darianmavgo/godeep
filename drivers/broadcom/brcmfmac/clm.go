package brcmfmac

import (
	"context"
	"encoding/binary"
)

// Regulatory download, the chunked iovar Linux brcmfmac uses after the
// firmware is running (firmware.c: DL_BEGIN / DL_END, dload_type CLM).
const (
	dlBegin   = 0x0002
	dlEnd     = 0x0004
	blobChunk = 1024

	BlobCLM   uint16 = 2
	BlobTxCap uint16 = 3
)

// LoadBlob downloads blob through iovar in blobChunk pieces. An empty blob
// is skipped. The header on each piece is flag, dload type, length, crc, data.
func (w *Device) LoadBlob(ctx context.Context, iovar string, kind uint16, blob []byte) error {
	if len(blob) == 0 {
		return nil
	}
	for off := 0; off < len(blob); off += blobChunk {
		end := off + blobChunk
		if end > len(blob) {
			end = len(blob)
		}
		var flag uint16
		if off == 0 {
			flag |= dlBegin
		}
		if end == len(blob) {
			flag |= dlEnd
		}
		if err := w.SetVar(ctx, iovar, encodeBlobChunk(flag, kind, blob[off:end])); err != nil {
			return err
		}
	}
	return nil
}

func encodeBlobChunk(flag, kind uint16, data []byte) []byte {
	b := make([]byte, 12+len(data))
	binary.LittleEndian.PutUint16(b[0:], flag)
	binary.LittleEndian.PutUint16(b[2:], kind)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(data)))
	binary.LittleEndian.PutUint32(b[8:], ieeeCRC(data))
	copy(b[12:], data)
	return b
}

// ieeeCRC is the IEEE CRC the firmware checks on a download chunk.
func ieeeCRC(data []byte) uint32 {
	var c uint32 = 0xffffffff
	for _, b := range data {
		c ^= uint32(b)
		for i := 0; i < 8; i++ {
			if c&1 != 0 {
				c = (c >> 1) ^ 0xedb88320
			} else {
				c >>= 1
			}
		}
	}
	return ^c
}
