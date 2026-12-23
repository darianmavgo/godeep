package godev

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"godeep/pkg/settings"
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

// The Mac's firmware is kept in godeep.db as well (the cache table,
// namespace firmware, keyed by the file's path in the repo), so a fresh
// checkout, Omarchy and macOS all get it back without copying it again
// from Asahi's /lib/firmware or macOS. GODEEPDATA's godeep.db comes
// first: macOS and Omarchy both mount it, and godeep owns it.
const firmwareNS = "firmware"

var firmwareDirs = []string{"drivers/broadcom/brcmfmac/fw", "drivers/broadcom/btbcm/fw", "drivers/apple/aop/fw", "drivers/apple/isp/fw"}

func init() {
	add("firmware", "sync the Mac's Wi-Fi and Bluetooth firmware with godeep.db (GODEEPDATA's, then this host's): restore missing files into drivers/broadcom/*/fw/, save the ones here", func(r *Run, _ []string) error {
		n, err := restoreFirmware(r)
		if err != nil {
			return err
		}
		m, err := saveFirmware(r)
		fmt.Printf("firmware: %d restored from godeep.db, %d saved to godeep.db\n", n, m)
		return err
	})
}

// firmwareStores are the godeep.db files to keep firmware in, GODEEPDATA's
// first. Call done when finished with them.
func (r *Run) firmwareStores() (stores []*settings.Store, done func()) {
	st, done := r.godeepDataStore()
	if st != nil {
		stores = append(stores, st)
	}
	if r.vars.store != nil {
		stores = append(stores, r.vars.store)
	}
	return stores, done
}

// firmwareFiles are the firmware files in the checkout, as repo paths.
func firmwareFiles(root string) []string {
	var out []string
	for _, dir := range firmwareDirs {
		ents, _ := os.ReadDir(filepath.Join(root, dir))
		for _, e := range ents {
			if e.IsDir() || e.Name() == "README.md" || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if info, err := e.Info(); err == nil && info.Size() > 0 {
				out = append(out, dir+"/"+e.Name())
			}
		}
	}
	return out
}

// firmwareKeyOK says key names a file directly in one of firmwareDirs.
func firmwareKeyOK(key string) bool {
	dir, name := path.Split(key)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	return slices.Contains(firmwareDirs, strings.TrimSuffix(dir, "/"))
}

// restoreFirmware writes every firmware file godeep.db has and the checkout
// lacks. It returns how many it wrote.
func restoreFirmware(r *Run) (int, error) {
	n := 0
	stores, done := r.firmwareStores()
	defer done()
	for _, st := range stores {
		c := st.Cache(firmwareNS)
		keys, err := c.Keys(r.ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "firmware: %v\n", err)
			continue
		}
		for _, k := range keys {
			if !firmwareKeyOK(k) {
				continue
			}
			dst := filepath.Join(r.root, filepath.FromSlash(k))
			if info, err := os.Stat(dst); err == nil && info.Size() > 0 {
				continue
			}
			e, ok, err := c.Get(r.ctx, k)
			if err != nil || !ok || len(e.Value) == 0 {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return n, err
			}
			if err := os.WriteFile(dst, e.Value, 0o644); err != nil {
				return n, err
			}
			fmt.Printf("firmware: %s <- godeep.db (%d bytes)\n", k, len(e.Value))
			n++
		}
	}
	return n, nil
}

// saveFirmware puts every firmware file of the checkout into each godeep.db
// that doesn't already hold the same bytes. It returns how many it wrote.
func saveFirmware(r *Run) (int, error) {
	files := firmwareFiles(r.root)
	n := 0
	stores, done := r.firmwareStores()
	defer done()
	for _, st := range stores {
		c := st.Cache(firmwareNS)
		for _, k := range files {
			b, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(k)))
			if err != nil {
				return n, err
			}
			sum := sha256.Sum256(b)
			if e, ok, err := c.Get(r.ctx, k); err == nil && ok && sha256.Sum256(e.Value) == sum {
				continue
			}
			meta := map[string]string{"sha256": hex.EncodeToString(sum[:]), "from": "godev firmware"}
			if err := c.Put(r.ctx, k, b, meta); err != nil {
				return n, fmt.Errorf("firmware: save %s: %w", k, err)
			}
			n++
		}
	}
	return n, nil
}
