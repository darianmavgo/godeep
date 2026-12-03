// Command btbond copies Linux's Bluetooth LE bonds into godeep's bonds file,
// so a mouse paired under Omarchy connects under godeep without pairing
// again (both use this Mac's controller and its public address).
//
//	sudo go run ./tools/btbond -o /path/to/GODEEPDATA/godeep/bt/bonds.json D9:DB:FC:07:93:16
//	sudo go run ./tools/btbond -json D9:DB:FC:07:93:16   # one line, for: write ram:bonds.json ...
//
// It reads /var/lib/bluetooth/ADAPTER/DEVICE/info (root only) and merges
// into the output file if it exists. The output holds the link keys: keep
// it as private as BlueZ's directory.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"godeep/net/bluetooth"
)

func main() {
	out := flag.String("o", "", "bonds file to write (merged if it exists); default stdout")
	oneLine := flag.Bool("json", false, "print compact one-line JSON")
	dir := flag.String("dir", "/var/lib/bluetooth", "BlueZ storage directory")
	adapter := flag.String("adapter", "", "adapter address (default: the only one)")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: btbond [-o FILE] [-json] [-adapter ADDR] DEVICE-ADDR...")
		os.Exit(2)
	}
	if err := run(*out, *oneLine, *dir, *adapter, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "btbond:", err)
		os.Exit(1)
	}
}

func run(out string, oneLine bool, dir, adapter string, addrs []string) error {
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
	if out != "" {
		if data, err := os.ReadFile(out); err == nil {
			if bonds, err = bluetooth.DecodeBonds(data); err != nil {
				return fmt.Errorf("%s: %w", out, err)
			}
		}
	}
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
		replaced := false
		for i := range bonds {
			if strings.EqualFold(bonds[i].Addr, b.Addr) {
				bonds[i], replaced = b, true
			}
		}
		if !replaced {
			bonds = append(bonds, b)
		}
		fmt.Fprintf(os.Stderr, "btbond: %s %s (%s)\n", b.Addr, b.Name, b.AddrType)
	}
	var data []byte
	var err error
	if oneLine {
		data, err = json.Marshal(struct {
			Bonds []bluetooth.Bond `json:"bonds"`
		}{bonds})
		data = append(data, '\n')
	} else {
		data, err = bluetooth.EncodeBonds(bonds)
	}
	if err != nil {
		return err
	}
	if out == "" {
		_, err = os.Stdout.Write(data)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return err
	}
	return os.WriteFile(out, data, 0o600)
}
