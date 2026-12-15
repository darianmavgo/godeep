package goboot

import (
	"flag"
	"fmt"
	"os"
	"time"

	"godeep/pkg/goboot/netload"
	"godeep/pkg/goboot/netslot"
)

// runPush is the destation side: send a GoDeep Image into a GoBoot boot slot.
//
//	godeep goboot push -addr HOST:5650 [-slot 1|2] [-select] [-boot] [IMAGE]
//
// With no -slot, the inactive slot is used (Status active, then the other one).
func runPush(args []string) error {
	fs := flag.NewFlagSet("push", flag.ExitOnError)
	addr := fs.String("addr", "", "GoBoot netload address (host:port); required")
	slotName := fs.String("slot", "", "1 or 2 (BOOTGODEEP1/BOOTGODEEP2); empty = inactive slot")
	doSelect := fs.Bool("select", true, "mark the slot active after push")
	doBoot := fs.Bool("boot", false, "ask GoBoot to reboot after push")
	timeout := fs.Duration("timeout", 30*time.Second, "dial timeout")
	fs.Parse(args)
	if *addr == "" {
		return fmt.Errorf("usage: goboot push -addr HOST:%d [-slot 1|2] [-select=false] [-boot] [IMAGE]", netslot.DefaultPort)
	}
	var slot netslot.Slot
	if *slotName != "" {
		var ok bool
		slot, ok = netslot.Parse(*slotName)
		if !ok {
			return fmt.Errorf("slot %q: want 1 or 2 (BOOTGODEEP1 / BOOTGODEEP2)", *slotName)
		}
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
		Slot:   slot, // empty => inactive
		Select: *doSelect,
		Boot:   *doBoot,
		Built:  st.ModTime(),
		From:   host,
	})
	if err != nil {
		return err
	}
	// Re-read status so we can print which slot was written when -slot was empty.
	which := string(slot)
	if which == "" {
		if text, err := cl.Status(); err == nil {
			// After select, active is the slot we wrote; without select, report inactive-of-previous.
			if *doSelect {
				which = string(netload.ActiveFromStatus(text))
			} else {
				which = string(netload.InactiveSlot(netload.ActiveFromStatus(text)))
				// After a non-select push to inactive, active is unchanged; InactiveSlot of
				// current active is still the slot we wrote.
			}
		} else {
			which = "?"
		}
	}
	sel := ""
	if *doSelect {
		sel = "; selected"
	}
	sec := res.Took.Seconds()
	if sec < 0.001 {
		sec = 0.001
	}
	label := which
	if s, ok := netslot.Parse(which); ok {
		label = netslot.Label(s)
	}
	fmt.Printf("goboot push: %s -> %s slot %s (%s): %d KB Image.gz in %.1fs (%.1f MB/s)%s\n",
		file, *addr, which, label, res.Gzipped/1024, res.Took.Seconds(),
		float64(res.Gzipped)/sec/1e6, sel)
	if *doBoot {
		fmt.Println("goboot push: reboot requested")
	} else {
		fmt.Println("goboot push: next GoBoot boot of the active slot runs it (-boot to reboot now)")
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
	slotName := fs.String("slot", "", "1 or 2")
	doBoot := fs.Bool("boot", false, "ask GoBoot to reboot after select")
	timeout := fs.Duration("timeout", 10*time.Second, "dial timeout")
	fs.Parse(args)
	if *addr == "" || *slotName == "" {
		return fmt.Errorf("usage: goboot netselect -addr HOST:%d -slot 1|2 [-boot]", netslot.DefaultPort)
	}
	slot, ok := netslot.Parse(*slotName)
	if !ok {
		return fmt.Errorf("slot %q: want 1 or 2", *slotName)
	}
	cl, conn, err := netload.Dial(*addr, *timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := cl.Select(slot, *doBoot); err != nil {
		return err
	}
	fmt.Printf("goboot: selected slot %s (%s)\n", slot, netslot.Label(slot))
	return nil
}
