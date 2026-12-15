package goboot

import (
	"flag"
	"fmt"
	"os"
	"time"

	"godeep/pkg/goboot/netload"
	"godeep/pkg/goboot/netslot"
)

// runPush is the destation side: send a GoDeep Image into a GoBoot net slot.
//
//	godeep goboot push -addr HOST:5650 -slot omarchy|macos [-select] [-boot] [IMAGE]
func runPush(args []string) error {
	fs := flag.NewFlagSet("push", flag.ExitOnError)
	addr := fs.String("addr", "", "GoBoot netload address (host:port); required")
	slotName := fs.String("slot", "", "omarchy or macos (required)")
	doSelect := fs.Bool("select", true, "mark the slot active after push")
	doBoot := fs.Bool("boot", false, "ask GoBoot to reboot after push")
	timeout := fs.Duration("timeout", 30*time.Second, "dial timeout")
	fs.Parse(args)
	if *addr == "" || *slotName == "" {
		return fmt.Errorf("usage: goboot push -addr HOST:%d -slot omarchy|macos [-select=false] [-boot] [IMAGE]", netslot.DefaultPort)
	}
	slot, ok := netslot.Parse(*slotName)
	if !ok {
		return fmt.Errorf("slot %q: want omarchy or macos", *slotName)
	}
	file := "bin/godeep-arm64/godeep-applem1.img"
	if fs.NArg() >= 1 {
		file = fs.Arg(0)
	}
	img, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	st, err := os.Stat(file)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	cl, conn, err := netload.Dial(*addr, *timeout)
	if err != nil {
		return fmt.Errorf("dial %s: %w", *addr, err)
	}
	defer conn.Close()
	if msg, err := cl.Hello(); err != nil {
		return err
	} else {
		fmt.Printf("goboot push: %s\n", msg)
	}
	res, err := cl.Put(img, netload.PushOptions{
		Slot:   slot,
		Select: *doSelect,
		Boot:   *doBoot,
		Built:  st.ModTime(),
		From:   host,
	})
	if err != nil {
		return err
	}
	sel := ""
	if *doSelect {
		sel = "; selected"
	}
	sec := res.Took.Seconds()
	if sec < 0.001 {
		sec = 0.001
	}
	fmt.Printf("goboot push: %s -> %s slot %s: %d KB Image.gz in %.1fs (%.1f MB/s)%s\n",
		file, *addr, slot, res.Gzipped/1024, res.Took.Seconds(),
		float64(res.Gzipped)/sec/1e6, sel)
	if *doBoot {
		fmt.Println("goboot push: reboot requested")
	} else {
		fmt.Println("goboot push: next GoBoot boot of the active net slot runs it (-boot to reboot now)")
	}
	return nil
}

// runNetStatus queries a GoBoot netload server.
func runNetStatus(args []string) error {
	fs := flag.NewFlagSet("netstatus", flag.ExitOnError)
	addr := fs.String("addr", "", "GoBoot netload address (host:port)")
	timeout := fs.Duration("timeout", 10*time.Second, "dial timeout")
	fs.Parse(args)
	if *addr == "" {
		return fmt.Errorf("usage: goboot netstatus -addr HOST:%d", netslot.DefaultPort)
	}
	cl, conn, err := netload.Dial(*addr, *timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	text, err := cl.Status()
	if err != nil {
		return err
	}
	fmt.Print(text)
	return nil
}

// runNetSelect marks a slot active (and optionally reboots).
func runNetSelect(args []string) error {
	fs := flag.NewFlagSet("netselect", flag.ExitOnError)
	addr := fs.String("addr", "", "GoBoot netload address (host:port)")
	slotName := fs.String("slot", "", "omarchy or macos")
	doBoot := fs.Bool("boot", false, "ask GoBoot to reboot after select")
	timeout := fs.Duration("timeout", 10*time.Second, "dial timeout")
	fs.Parse(args)
	if *addr == "" || *slotName == "" {
		return fmt.Errorf("usage: goboot netselect -addr HOST:%d -slot omarchy|macos [-boot]", netslot.DefaultPort)
	}
	slot, ok := netslot.Parse(*slotName)
	if !ok {
		return fmt.Errorf("slot %q: want omarchy or macos", *slotName)
	}
	cl, conn, err := netload.Dial(*addr, *timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := cl.Select(slot, *doBoot); err != nil {
		return err
	}
	fmt.Printf("goboot: selected %s\n", slot)
	return nil
}
