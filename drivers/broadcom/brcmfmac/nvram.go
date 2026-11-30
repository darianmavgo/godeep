package brcmfmac

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
)

const (
	trxMagic     = 0x30524448 // "HDR0"
	trxHeaderLen = 28
)

// ParseTRX validates a Broadcom firmware image. If it starts with a TRX header
// ("HDR0"), it validates length/offsets and returns the code payload; otherwise
// it returns bin as-is (raw ARM image).
func ParseTRX(bin []byte) ([]byte, error) {
	if len(bin) < 16 {
		return nil, errors.New("brcmfmac: firmware image too short")
	}
	if binary.LittleEndian.Uint32(bin[0:]) != trxMagic {
		return bin, nil
	}
	if len(bin) < trxHeaderLen {
		return nil, errors.New("brcmfmac: truncated TRX header")
	}
	length := int(binary.LittleEndian.Uint32(bin[4:]))
	if length < trxHeaderLen || length > len(bin) {
		return nil, errors.New("brcmfmac: invalid TRX length")
	}
	return bin[trxHeaderLen:length], nil
}

// PackNVRAM converts a Broadcom/Apple text nvram.txt into the binary NVRAM
// image uploaded at the top of TCM (Linux brcmf_fw_nvram_strip):
//   - strips '#' comments, carriage returns, and blank lines
//   - emits NUL-terminated "key=value" strings
//   - pads with NULs to a 4-byte boundary (with at least one extra NUL)
//   - appends the 32-bit length token: (^words << 16) | words
func PackNVRAM(raw []byte) []byte {
	var buf bytes.Buffer
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if line == "" || !strings.ContainsRune(line, '=') {
			continue
		}
		buf.WriteString(line)
		buf.WriteByte(0)
	}
	// Terminate variable list and pad to 4-byte boundary.
	buf.WriteByte(0)
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
	words := uint32(buf.Len() / 4)
	token := ((^words) << 16) | (words & 0xffff)
	var foot [4]byte
	binary.LittleEndian.PutUint32(foot[:], token)
	buf.Write(foot[:])
	return buf.Bytes()
}
