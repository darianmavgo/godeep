//go:build godeep

package main

import (
	"context"
	"fmt"
	"time"

	"godeep/assets/dtb"
	"godeep/board/goboot"
	"godeep/drivers/apple/spihid"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/input"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
	"godeep/pkg/goboot/menu"
)

func init() {
	dev.Register(spihid.Driver(func(base uint64) mmio.Regs { return mmio.Window{Base: base} }))
}

// startKeyboard brings up the built-in MacBook SPI keyboard in polled mode
// using GoBoot's compiled-in J316s FDT. Call stop() before handing off to a
// kernel so no background goroutines or SPI transfers remain active.
func startKeyboard() (events <-chan input.Event, stop func(), err error) {
	root, err := fdt.Parse(dtb.J316s)
	if err != nil {
		return nil, nil, err
	}
	var node *fdt.Node
	root.Walk(func(n *fdt.Node) {
		if node == nil && n.Compatible(spihid.Compatible) {
			node = n
		}
	})
	if node == nil {
		return nil, nil, fmt.Errorf("menu: no %s node in built-in DTB", spihid.Compatible)
	}
	cfg, err := spihid.ConfigFromFDT(node)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	mgr := dev.NewManager(proc.NewTable(), nil, goboot.DMA())
	p := mgr.Start(ctx, []dev.Node{{Name: "spihid0", Compatible: spihid.Compatible, Config: cfg}})
	gctx, gcancel := context.WithTimeout(ctx, 2*time.Second)
	svc, err := mgr.Get(gctx, "spihid0")
	gcancel()
	if err != nil {
		cancel()
		wctx, wcancel := context.WithTimeout(context.Background(), time.Second)
		p.Wait(wctx)
		wcancel()
		return nil, nil, err
	}
	var kbSrc input.Source
	for _, s := range input.All(svc) {
		if s.InputKind() == "keyboard" {
			kbSrc = s
			break
		}
	}
	if kbSrc == nil {
		cancel()
		wctx, wcancel := context.WithTimeout(context.Background(), time.Second)
		p.Wait(wctx)
		wcancel()
		return nil, nil, fmt.Errorf("menu: spihid0 has no keyboard source")
	}
	ch := kbSrc.Subscribe(ctx)
	return ch, func() {
		cancel()
		wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer wcancel()
		p.Wait(wctx)
	}, nil
}

// hidToMenuKey maps USB HID keyboard usage codes (input.Event.Code) to menu.Key.
func hidToMenuKey(e input.Event) menu.Key {
	if e.Kind != input.KeyDown {
		return menu.KeyNone
	}
	switch e.Code {
	case 0x52, 0x0e: // Up arrow, 'k'
		return menu.KeyUp
	case 0x51, 0x0d: // Down arrow, 'j'
		return menu.KeyDown
	case 0x28, 0x58: // Enter, Keypad Enter
		return menu.KeyEnter
	case 0x2c: // Space
		return menu.KeySpace
	case 0x29: // Escape
		return menu.KeyEsc
	default:
		if e.Code >= 0x1e && e.Code <= 0x26 { // '1'..'9'
			return menu.KeyDigit1 + menu.Key(e.Code-0x1e)
		}
		return menu.KeyNone
	}
}

// runBootMenu displays a Tokyo Night boot picker on GoBoot's framebuffer
// console and returns the chosen entry. If timeout == 0 and no key is pressed,
// it returns the default entry immediately without waiting.
func runBootMenu(cfg *menu.Config) menu.Entry {
	st := menu.NewState(cfg)
	if len(st.Entries) == 1 || cfg.Timeout == 0 {
		return st.Entries[st.Selected]
	}

	evCh, stopKB, kerr := startKeyboard()
	if kerr != nil {
		say("menu: keyboard unavailable (%v); booting default %q\n", kerr, st.Entries[st.Selected].Title)
		return st.Entries[st.Selected]
	}
	defer stopKB()

	renderMenu(st)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for !st.Confirmed {
		select {
		case ev, ok := <-evCh:
			if !ok {
				st.Confirmed = true
				break
			}
			if st.HandleKey(hidToMenuKey(ev)) {
				renderMenu(st)
			}
		case <-ticker.C:
			if st.Tick() {
				renderMenu(st)
			}
		}
	}
	// Reset console colors and announce selection.
	say("\x1b[0m\n")
	return st.Entries[st.Selected]
}

// renderMenu draws a Tokyo Night boot menu using ANSI escape codes on
// simplefb.Console.
func renderMenu(st *menu.State) {
	// Clear screen and move cursor home.
	say("\x1b[2J\x1b[H")
	say("\x1b[1;36m  GoBoot %s\x1b[0m  \x1b[90m—  Apple Silicon Direct Boot (zero m1n1 / U-Boot / GRUB)\x1b[0m\n", commit)
	say("\x1b[90m  ──────────────────────────────────────────────────────────────────────\x1b[0m\n\n")
	for i, e := range st.Entries {
		num := i + 1
		if i == st.Selected {
			say("  \x1b[1;32m▸ [%d] %s\x1b[0m\n", num, e.Title)
			if e.Initrd != "" {
				say("        \x1b[36mkernel:\x1b[0m %s  \x1b[36minitrd:\x1b[0m %s\n", e.Kernel, e.Initrd)
			} else {
				say("        \x1b[36mkernel:\x1b[0m %s\n", e.Kernel)
			}
		} else {
			say("    \x1b[37m[%d] %s\x1b[0m\n", num, e.Title)
		}
	}
	say("\n\x1b[90m  ──────────────────────────────────────────────────────────────────────\x1b[0m\n")
	if st.TimerStopped {
		say("  \x1b[33mCountdown paused\x1b[0m  •  ↑/↓ or j/k: select  •  Enter: boot  •  1-9: quick boot\n")
	} else {
		say("  \x1b[36mBooting %s in %d s\x1b[0m  •  ↑/↓: select  •  Space: pause  •  Enter: boot now\n",
			st.Entries[st.Selected].Title, st.RemainingSec)
	}
}
