package godev

import (
	"os"
	"path/filepath"
	"strings"
)

// missingMacFirmware names the Mac drivers whose firmware isn't in the
// checkout. The files are Apple's and gitignored (tools/omarchy/wififw.sh,
// btfw.sh copy them), so an image built without them boots with no Wi-Fi
// or no Bluetooth and says so only in the Mac's log.
func missingMacFirmware(root string) []string {
	var missing []string
	wifi := filepath.Join(root, "drivers", "broadcom", "brcmfmac", "fw")
	for _, f := range []string{"firmware.bin", "nvram.txt", "clm.blob", "txcap.blob"} {
		if st, err := os.Stat(filepath.Join(wifi, f)); err != nil || st.Size() == 0 {
			missing = append(missing, "Wi-Fi (brcmfmac)")
			break
		}
	}
	bt := false
	ents, _ := os.ReadDir(filepath.Join(root, "drivers", "broadcom", "btbcm", "fw"))
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, "brcmbt") && strings.HasSuffix(n, ".bin") {
			if info, err := e.Info(); err == nil && info.Size() > 0 {
				bt = true
				break
			}
		}
	}
	if !bt {
		missing = append(missing, "Bluetooth (btbcm)")
	}
	return missing
}
