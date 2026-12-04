// Command btbond copies Linux's Bluetooth bonds (LE and classic) into
// godeep's settings database, so a device paired under Omarchy connects
// under godeep without pairing again (both use this Mac's controller and
// its public address).
//
//	go build -o bin/linux-arm64/btbond ./tools/btbond
//	sudo bin/linux-arm64/btbond D9:DB:FC:07:93:16          # into /mnt/godeepdata/godeep/godeep.db
//	sudo bin/linux-arm64/btbond -data DIR ADDR...           # another GODEEPDATA (hosted: ~/.config/GoDeep/User Data)
//	sudo bin/linux-arm64/btbond -json ADDR...               # print a JSON bonds file instead (bt load PATH.json)
//
// It reads /var/lib/bluetooth/ADAPTER/DEVICE/info (root only) and puts
// each bond in the database (pkg/settings, namespace bluetooth.bonds),
// replacing that device's. The database holds the keys: keep the
// partition as private as BlueZ's directory.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"godeep/board/hosted"
	"godeep/net/bluetooth"
	"godeep/pkg/settings"
)

func main() {
	data := flag.String("data", "/mnt/godeepdata", "GODEEPDATA's mount point (the database is godeep/godeep.db in it)")
	asJSON := flag.Bool("json", false, "print a JSON bonds file to stdout instead of writing the database")
	dir := flag.String("dir", "/var/lib/bluetooth", "BlueZ storage directory")
	adapter := flag.String("adapter", "", "adapter address (default: the only one)")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: btbond [-data DIR | -json] [-adapter ADDR] DEVICE-ADDR...")
		os.Exit(2)
	}
	if err := run(*data, *asJSON, *dir, *adapter, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "btbond:", err)
		os.Exit(1)
	}
}

func run(data string, asJSON bool, dir, adapter string, addrs []string) error {
	if adapter == "" {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		var found []string
		for _, e := range ents {
			if e.IsDir() && strings.Count(e.Name(), ":") == 5 {
				found = append(found, e.Name())
			}
		}
		if len(found) != 1 {
			return fmt.Errorf("%d adapters in %s; pick one with -adapter", len(found), dir)
		}
		adapter = found[0]
	}
	var bonds []bluetooth.Bond
	for _, a := range addrs {
		a = strings.ToUpper(a)
		info, err := os.ReadFile(filepath.Join(dir, adapter, a, "info"))
		if err != nil {
			return err
		}
		b, err := bluetooth.ParseBlueZInfo(a, info)
		if err != nil {
			return fmt.Errorf("%s: %w", a, err)
		}
		bonds = append(bonds, b)
		kind := b.AddrType
		if b.Classic() {
			kind = "BR/EDR"
		}
		fmt.Fprintf(os.Stderr, "btbond: %s %s (%s)\n", b.Addr, b.Name, kind)
	}
	if asJSON {
		out, err := bluetooth.EncodeBonds(bonds)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(out)
		return err
	}
	vol, err := hosted.OpenHostDir(data)
	if err != nil {
		return err
	}
	st := settings.Open(vol)
	ctx := context.Background()
	for _, b := range bonds {
		if err := st.Put(ctx, settings.BluetoothBonds, b.Addr, b); err != nil {
			return err
		}
	}
	giveBack(filepath.Join(data, "godeep"), filepath.Join(data, settings.File))
	fmt.Fprintf(os.Stderr, "btbond: %d bond(s) in %s\n", len(bonds), filepath.Join(data, settings.File))
	return nil
}

// giveBack hands files made under sudo to the user who ran it (on FAT the
// mount decides, and this changes nothing).
func giveBack(paths ...string) {
	uid, err1 := strconv.Atoi(os.Getenv("SUDO_UID"))
	gid, err2 := strconv.Atoi(os.Getenv("SUDO_GID"))
	if err1 != nil || err2 != nil {
		return
	}
	for _, p := range paths {
		os.Lchown(p, uid, gid)
	}
}
