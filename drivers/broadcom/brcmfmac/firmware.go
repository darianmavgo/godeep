package brcmfmac

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
)

// fw/ is filled by `make wififw` and otherwise contains only a README.
// Apple's firmware is gitignored, so a checkout without that step embeds
// nothing the radio can boot.
//
//go:embed fw
var fwFS embed.FS

// LoadFirmware reads the blobs copied by `make wififw`. A missing file is
// an empty slice, not an error. Any other read error is returned.
func LoadFirmware() (Firmware, error) {
	var fw Firmware
	var err error
	if fw.Image, err = readFW("firmware.bin"); err != nil {
		return Firmware{}, err
	}
	if fw.NVRAM, err = readFW("nvram.txt"); err != nil {
		return Firmware{}, err
	}
	if fw.CLM, err = readFW("clm.blob"); err != nil {
		return Firmware{}, err
	}
	if fw.TxCap, err = readFW("txcap.blob"); err != nil {
		return Firmware{}, err
	}
	return fw, nil
}

func readFW(name string) ([]byte, error) {
	b, err := fwFS.ReadFile("fw/" + name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("brcmfmac: fw/%s: %w", name, err)
	}
	return b, nil
}
