package netbringup

import (
	"fmt"

	"godeep/drivers/broadcom/brcmfmac"
)

// FirmwareInfo is whether the GoBoot / kernel image embedded radio blobs.
type FirmwareInfo struct {
	OK     bool
	Image  int
	NVRAM  int
	CLM    int
	TxCap  int
	Detail string
}

func (f FirmwareInfo) String() string {
	if f.Detail != "" {
		return f.Detail
	}
	if !f.OK {
		return fmt.Sprintf("missing (trx=%d nvram=%d clm=%d txcap=%d)", f.Image, f.NVRAM, f.CLM, f.TxCap)
	}
	return fmt.Sprintf("ok (trx=%d nvram=%d clm=%d txcap=%d)", f.Image, f.NVRAM, f.CLM, f.TxCap)
}

// CheckFirmware reports whether brcmfmac.LoadFirmware found a bootable set.
// Empty blobs are normal in a checkout without `make wififw`.
func CheckFirmware() FirmwareInfo {
	fw, err := brcmfmac.LoadFirmware()
	if err != nil {
		return FirmwareInfo{Detail: "read error: " + err.Error()}
	}
	info := FirmwareInfo{
		Image: len(fw.Image), NVRAM: len(fw.NVRAM),
		CLM: len(fw.CLM), TxCap: len(fw.TxCap),
	}
	info.OK = len(fw.Image) > 0 && len(fw.NVRAM) > 0
	return info
}
