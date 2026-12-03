package brcmfmac

import (
	"context"
	"encoding/binary"
)

// Blob download (CLM, TxCap, calibration), the chunked iovar Linux
// brcmfmac uses after the firmware is running (common.c brcmf_c_download,
// fwil_types.h): every chunk carries the downloader version in the flag's
// top nibble, dload_type CLM whatever the blob, and crc 0.
const (
	dlBegin      = 0x0002
	dlEnd        = 0x0004
	dlHandlerVer = 1 << 12 // DLOAD_HANDLER_VER << DLOAD_FLAG_VER_SHIFT
	blobChunk    = 1400    // MAX_CHUNK_LEN

	BlobCLM uint16 = 2 // DL_TYPE_CLM: Linux sends it for every blob
	// BlobTxCap was 3; Linux has no such type and sends CLM for txcap too.
	BlobTxCap = BlobCLM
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
	binary.LittleEndian.PutUint16(b[0:], flag|dlHandlerVer)
	binary.LittleEndian.PutUint16(b[2:], kind)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(data)))
	binary.LittleEndian.PutUint32(b[8:], 0) // crc: Linux sends 0
	copy(b[12:], data)
	return b
}
