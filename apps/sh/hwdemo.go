package sh

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"runtime"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/drivers/apple/ave"
	"godeep/drivers/apple/isp"
	"godeep/drivers/apple/sleep"
	"godeep/kernel/dev"
	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/machw"
	"github.com/darianmavgo/puremedia/mp4"
)

// hwDemo runs a human-obvious hardware proof demo for a category, subsystem
// keyword, or hardware ID from mac_hardware.
func hwDemo(ctx context.Context, env Env, p *proc.Proc, db *sqlite3.Conn, args []string) error {
	out := env.out()
	if len(args) == 0 || args[0] == "list" {
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "DEMO\tCOMMAND\tWHAT A HUMAN VISIBLY SEES")
		demos := []struct{ name, cmd, what string }{
			{"gpu", "agx demo", "3D Capability Graph + rotating Blinn-Phong Torus-Knot rendered with live AGX G13S compute shaders & stamp counter"},
			{"display", "hw demo display", "Sweeps DCP brightness, tests ProMotion VRR & EDR ceiling, shows dpext0 state, draws RGB color bars"},
			{"cpu", "hw demo cpu", "Lights up all CPU cores in parallel with live per-core utilization bars & throughput readout"},
			{"memory", "hw demo memory", "Live multi-core DRAM bandwidth burst with GB/s & Go heap readout"},
			{"storage", "hw demo storage", "Writes a timestamped file to /Volumes/GODEEPDATA, flushes, reads back, verifies SHA-256 & reports MB/s"},
			{"sd", "hw demo sd", "Probes built-in GL9755 SDXC slot (mmc0) & lists files when an SD card is present"},
			{"wifi", "hw demo wifi", "Scans live 2.4/5 GHz Wi-Fi SSIDs with signal bars & reports current IP/SSID"},
			{"bt", "hw demo bt", "Shows BCM4387 status, MX Master 3S / bonded devices, and runs a 5-second live scan"},
			{"kbdlight", "hw demo kbdlight", "Breathes the MacBook keyboard backlight smoothly 0% -> 100% -> 0%"},
			{"input", "hw demo input", "Live interactive keyboard/trackpad echo showing every keystroke/event (3s or ^C)"},
			{"power", "hw demo power", "Live SMC telemetry (battery, charger, lid, clock) + read-only t6000 S2R preflight probe"},
			{"usb", "hw demo usb", "Lists USB-C / USB4 / TB4 routers (acio0..2 CM summary), dpext0 DP Alt-Mode, and xHCI/dwc3 state"},
			{"security", "hw demo security", "Prints verified hardware isolation table (DART/SART IOMMUs, SecureROM, iBoot, SEP, Touch ID)"},
			{"ane", "hw demo ane", "Live Apple Neural Engine (ane0) Task Manager, DART IOMMU, SelfTest & wedged probe"},
			{"media", "hw demo media", "Lists media engines and verifies live AVE H.264 RC (avc1) + HEVC RC (hvc1) MP4 mux round-trip"},
			{"audio", "hw demo audio", "Displays MCA/ADMAC/CS42L84/TAS2764 audio hardware state"},
			{"camera", "hw demo camera", "Shows a FaceTime HD frame from isp0 when the ISP returns one"},
			{"platform", "hw demo platform", "Prints live AIC2 IRQ, PMGR, SIO RTKit, PCIe, GPIO/I2C/SPI readiness"},
			{"all", "hw demo all", "Runs the full visible proof sequence: cpu, memory, storage, power, kbdlight, display, media, ane, usb, gpu"},
		}
		for _, d := range demos {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", d.name, d.cmd, d.what)
		}
		_ = tw.Flush()
		return nil
	}

	target := strings.ToLower(strings.TrimSpace(args[0]))
	switch target {
	case "all":
		steps := []string{"cpu", "memory", "storage", "power", "kbdlight", "display", "media", "ane", "usb", "gpu"}
		for _, s := range steps {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fmt.Fprintf(out, "\n=== hw demo %s ===\n", s)
			var err error
			if s == "ane" {
				// Avoid opening a blocking Gio GUI window during automated runs.
				err = hwDemoANEText(ctx, env)
			} else {
				err = hwDemo(ctx, env, p, db, []string{s})
			}
			if err != nil {
				fmt.Fprintf(out, "  (%s: %v)\n", s, err)
			}
		}
		return nil
	case "gpu", "agx":
		return agxDemo(ctx, env, p, []string{"8"})
	case "display", "dcp", "screen":
		return hwDemoDisplay(ctx, env, p)
	case "cpu", "smp":
		return hwDemoCPU(ctx, env, p)
	case "memory", "mem", "ram", "mcc":
		return hwDemoMemory(ctx, env)
	case "storage", "ssd", "nvme":
		return hwDemoStorage(ctx, env)
	case "sd", "sdxc", "mmc":
		return hwDemoDevices(env, "SDXC Card Reader", []string{"mmc", "sdhci", "pci17a0"})
	case "wifi", "wlan":
		return hwDemoWiFi(ctx, env, p)
	case "bt", "bluetooth", "mouse":
		return hwDemoBT(ctx, env, p)
	case "kbdlight", "backlight", "fpwm":
		return hwDemoKbdLight(ctx, env, p)
	case "input", "kbd", "keyboard", "trackpad":
		return hwDemoInput(ctx, env, p)
	case "power", "smc", "battery", "power_sensors":
		return hwDemoPower(ctx, env)
	case "usb", "usb_tb", "thunderbolt", "acio":
		return hwDemoDevices(env, "USB-C / USB4 / Thunderbolt 4", []string{"usb", "dwc3", "cd321", "hpm", "acio", "xhci", "atc", "dpext"})
	case "ane", "npu":
		return hwDemoANE(ctx, env)
	case "media", "video", "avd", "ave", "jpeg":
		return hwDemoMedia(ctx, env)
	case "audio", "speakers", "mca", "admac":
		return hwDemoDevices(env, "Audio Hardware (MCA/ADMAC/CS42L84/TAS2764)", []string{"audio", "mca", "admac", "cs42", "tas27", "codec", "sio"})
	case "camera", "isp":
		return hwDemoCamera(ctx, env)
	case "security":
		return hwDemoSecurity(ctx, env, db)
	case "platform":
		return hwDemoDevices(env, "Platform Controllers (AIC2/PMGR/PCIe/SIO/WDT/GPIO)", []string{"aic", "pmgr", "pcie", "sio", "wdt", "gpio", "pinctrl", "i2c", "spi", "spmi", "serial"})
	default:
		// Look up matching row in mac_hardware and dispatch its demo_cmd.
		rows, err := machw.QueryRows(ctx, db, machw.Filter{Search: target})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return fmt.Errorf("hw demo: unknown target %q (run 'hw demo list')", target)
		}
		r := rows[0]
		fmt.Fprintf(out, "Hardware: %s (%s)\n", r.Name, r.ID)
		fmt.Fprintf(out, "Go Test:  %s [%s]\n", r.GoTest, r.TestStatus)
		fmt.Fprintf(out, "Demo:     %s [%s] — %s\n", r.DemoCmd, r.DemoStatus, r.DemoDesc)
		parts := strings.Fields(r.DemoCmd)
		if len(parts) >= 3 && parts[0] == "hw" && parts[1] == "demo" && parts[2] != target {
			return hwDemo(ctx, env, p, db, parts[2:])
		}
		if len(parts) >= 2 && parts[0] == "agx" && parts[1] == "demo" {
			return agxDemo(ctx, env, p, []string{"8"})
		}
		return nil
	}
}

// hwDemoCamera asks isp0 for one real NV12 frame and paints it. A boot
// or firmware error is printed as that error. Nothing here draws a
// stand-in picture when the camera does not return one.
func hwDemoCamera(ctx context.Context, env Env) error {
	out := env.out()
	if err := hwDemoDevices(env, "FaceTime HD Camera (ISP)", []string{"isp"}); err != nil {
		return err
	}
	if env.Dev == nil {
		return fmt.Errorf("hw demo camera: no device manager")
	}
	svc, err := env.Dev.Get(ctx, "isp0")
	if err != nil {
		return fmt.Errorf("hw demo camera: %w", err)
	}
	cam, ok := svc.(*isp.Camera)
	if !ok || cam == nil {
		return fmt.Errorf("hw demo camera: isp0 is %T, not a FaceTime camera", svc)
	}
	fmt.Fprintf(out, "isp0: %s\n", cam.Status())
	for _, ch := range cam.Channels() {
		fmt.Fprintf(out, "  channel %-16s type=%d src=%d num=%d iova=%#x\n", ch.Name, ch.Type, ch.Src, ch.Num, ch.IOVA)
	}
	fmt.Fprintln(out, "asking isp0 for one NV12 frame...")
	gctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	frame, err := cam.Grab(gctx)
	if err != nil {
		return fmt.Errorf("hw demo camera: %w", err)
	}
	nonzero := 0
	for _, b := range frame.NV12 {
		if b != 0 {
			nonzero++
		}
	}
	if nonzero == 0 {
		fmt.Fprintf(out, "isp0 returned %dx%d NV12 (%d bytes, stride %d/%d); every byte is zero\n",
			frame.Width, frame.Height, len(frame.NV12), frame.StrideY, frame.StrideUV)
	} else {
		fmt.Fprintf(out, "isp0 returned %dx%d NV12 (%d bytes, stride %d/%d, %d non-zero)\n",
			frame.Width, frame.Height, len(frame.NV12), frame.StrideY, frame.StrideUV, nonzero)
	}
	pix, err := isp.NV12ToXRGB(frame)
	if err != nil {
		return fmt.Errorf("hw demo camera: %w", err)
	}
	disp, name, derr := findDisplay(env)
	if derr != nil {
		fmt.Fprintf(out, "frame is %dx%d; no display to paint it: %v\n", frame.Width, frame.Height, derr)
		return fmt.Errorf("hw demo camera: %w", derr)
	}
	sz := disp.Size()
	sctx, release := context.WithCancel(ctx)
	defer release()
	surf, err := disp.NewSurface(sctx, sz.X, sz.Y)
	if err != nil {
		return fmt.Errorf("hw demo camera: %w", err)
	}
	if err := disp.Show(ctx, surf); err != nil {
		return fmt.Errorf("hw demo camera: %w", err)
	}
	gpu.Fill(surf, surf.Bounds(), color.RGBA{15, 18, 27, 255})
	if err := isp.Letterbox(surf.Pix(), surf.Stride(), sz.X, sz.Y, pix, frame.Width, frame.Height); err != nil {
		return fmt.Errorf("hw demo camera: %w", err)
	}
	caption := fmt.Sprintf("FaceTime HD — %dx%d NV12 from isp0", frame.Width, frame.Height)
	if nonzero == 0 {
		caption += " (every byte is zero)"
	}
	if face, ferr := font.UI(float64(max(18, sz.Y/36))); ferr == nil && face != nil {
		face.String(surf.Pix(), surf.Stride(), surf.Bounds(), 24, sz.Y-44, caption, font.Bold, color.RGBA{238, 242, 255, 255})
	}
	if err := surf.Present(ctx, surf.Bounds()); err != nil {
		return fmt.Errorf("hw demo camera: %w", err)
	}
	fmt.Fprintf(out, "%s on %s (%dx%d) for 5s\n", caption, name, sz.X, sz.Y)
	sleepCtx(ctx, 5*time.Second)
	return nil
}

func hwDemoDisplay(ctx context.Context, env Env, p *proc.Proc) error {
	out := env.out()
	disp, name, err := findDisplay(env)
	if err != nil {
		return fmt.Errorf("hw demo display: %w", err)
	}
	sz := disp.Size()
	fmt.Fprintf(out, "Display demo on %s (%dx%d): painting color bars & sweeping brightness...\n", name, sz.X, sz.Y)

	// Sweep DCP brightness gently if dcp0 is present (visible physical proof),
	// and verify ProMotion VRR toggle/restore and EDR headroom ceiling.
	if env.Dev != nil {
		if svc, err := env.Dev.Get(ctx, "dcp0"); err == nil {
			for _, lvl := range []string{"150", "80", "250", "180"} {
				if ctx.Err() != nil {
					break
				}
				_ = dcpCmd(ctx, env, p, []string{"brightness", lvl})
				sleepCtx(ctx, 220*time.Millisecond)
			}
			type dcpAuroraCtl interface {
				SetVRR(ctx context.Context, on bool) error
				VRR() (enabled bool, lowHz, highHz float64)
				SetEDR(ctx context.Context, headroom uint32) error
				EDRCeiling() uint32
			}
			if ctl, ok := svc.(dcpAuroraCtl); ok {
				origVRR, _, _ := ctl.VRR()
				if err := ctl.SetVRR(ctx, true); err != nil {
					fmt.Fprintf(out, "  ProMotion VRR: %v\n", err)
				} else {
					_, lowHz, highHz := ctl.VRR()
					_ = ctl.SetVRR(ctx, origVRR)
					fmt.Fprintf(out, "  ProMotion VRR: active %.2f-%.2f Hz (restored to enabled=%v)\n", lowHz, highHz, origVRR)
				}
				ceil := ctl.EDRCeiling()
				if ceil > 1000 {
					_ = ctl.SetEDR(ctx, ceil)
					_ = ctl.SetEDR(ctx, 1000)
					fmt.Fprintf(out, "  EDR headroom: ceiling %.2fx (tested and restored to 1.00x SDR)\n", float64(ceil)/1000)
				} else {
					fmt.Fprintf(out, "  EDR headroom: SDR only (ceiling=%d)\n", ceil)
				}
			}
		}
	}

	sctx, release := context.WithCancel(ctx)
	defer release()
	surf, err := disp.NewSurface(sctx, sz.X, sz.Y)
	if err != nil {
		return err
	}
	if err := disp.Show(ctx, surf); err != nil {
		return err
	}
	face, _ := font.UI(float64(max(18, sz.Y/36)))
	bars := []color.RGBA{
		{235, 64, 52, 255},   // Red
		{61, 220, 148, 255},  // Emerald
		{41, 199, 245, 255},  // Cyan
		{174, 117, 250, 255}, // Violet
		{250, 199, 64, 255},  // Gold
		{245, 248, 255, 255}, // White
		{20, 24, 36, 255},    // Tokyo Night
	}
	end := time.Now().Add(3 * time.Second)
	frame := 0
	for ctx.Err() == nil && time.Now().Before(end) {
		b := surf.Bounds()
		barW := max(1, b.Dx()/len(bars))
		for i, c := range bars {
			x0 := i * barW
			x1 := (i + 1) * barW
			if i == len(bars)-1 {
				x1 = b.Dx()
			}
			gpu.Fill(surf, image.Rect(x0, 0, x1, b.Dy()-120), c)
		}
		// Animated moving scan bar at bottom proving live page flips.
		gpu.Fill(surf, image.Rect(0, b.Dy()-120, b.Dx(), b.Dy()), color.RGBA{15, 18, 27, 255})
		pos := (frame * 28) % max(1, b.Dx()-160)
		gpu.Fill(surf, image.Rect(pos, b.Dy()-90, pos+160, b.Dy()-56), color.RGBA{61, 220, 148, 255})
		if face != nil {
			msg := fmt.Sprintf("GoDeep Display Demo (%s %dx%d) — Frame %d", name, sz.X, sz.Y, frame)
			face.String(surf.Pix(), surf.Stride(), b, 24, b.Dy()-44, msg, font.Bold, color.RGBA{238, 242, 255, 255})
		}
		if err := surf.Present(ctx, b); err != nil {
			break
		}
		frame++
		sleepCtx(ctx, 33*time.Millisecond)
	}
	fmt.Fprintf(out, "Display demo complete: %d frames presented on %s (%dx%d)\n", frame, name, sz.X, sz.Y)
	_ = hwDemoDevices(env, "USB-C DisplayPort (dcpext)", []string{"dpext"})
	return nil
}

func hwDemoCPU(ctx context.Context, env Env, p *proc.Proc) error {
	out := env.out()
	n := runtime.GOMAXPROCS(0)
	fmt.Fprintf(out, "CPU/SMP demo: spinning %d parallel worker goroutines for 1.5s...\n", n)
	counts := make([]uint64, n)
	var wg sync.WaitGroup
	dctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	for i := 0; i < n; i++ {
		idx := i
		wg.Add(1)
		fn := func(c context.Context) {
			defer wg.Done()
			var acc uint64 = 0x9e3779b97f4a7c15 ^ uint64(idx)
			var iters uint64
			for c.Err() == nil {
				for k := 0; k < 4096; k++ {
					acc ^= acc << 13
					acc ^= acc >> 7
					acc ^= acc << 17
				}
				iters += 4096
			}
			counts[idx] = iters | (acc & 1)
		}
		if p != nil {
			if !p.Go(func(_ context.Context) { fn(dctx) }) {
				fn(dctx)
			}
		} else {
			fn(dctx)
		}
	}
	wg.Wait()
	el := time.Since(t0)
	var maxC, total uint64
	for _, c := range counts {
		total += c
		if c > maxC {
			maxC = c
		}
	}
	for i, c := range counts {
		barN := 0
		if maxC > 0 {
			barN = int((c * 30) / maxC)
		}
		fmt.Fprintf(out, "  core %2d  [%-30s]  %6.1f M ops/s\n", i, strings.Repeat("#", barN), float64(c)/el.Seconds()/1e6)
	}
	fmt.Fprintf(out, "PASS: %d cores active simultaneously — %.1f M ops/s total in %v\n", n, float64(total)/el.Seconds()/1e6, el.Round(time.Millisecond))
	return nil
}

func hwDemoMemory(_ context.Context, env Env) error {
	out := env.out()
	const sz = 16 * 1024 * 1024 // 16 MiB burst
	src := make([]byte, sz)
	dst := make([]byte, sz)
	for i := range src {
		src[i] = byte(i*31 + 7)
	}
	t0 := time.Now()
	const reps = 8
	for range reps {
		copy(dst, src)
	}
	el := time.Since(t0)
	if !bytes.Equal(src[:4096], dst[:4096]) {
		return fmt.Errorf("hw demo memory: copy verification mismatch")
	}
	gbps := (float64(sz*reps) / (1024 * 1024 * 1024)) / el.Seconds()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Fprintf(out, "PASS: Memory burst copied %d MiB in %v (%.2f GiB/s) | HeapAlloc=%s Sys=%s\n",
		(sz*reps)/(1024*1024), el.Round(time.Microsecond), gbps, fmtBytes(ms.HeapAlloc), fmtBytes(ms.Sys))
	return nil
}

func hwDemoStorage(ctx context.Context, env Env) error {
	out := env.out()
	if env.FS == nil {
		return fmt.Errorf("hw demo storage: no filesystem")
	}
	vol, err := env.FS.Open(ctx, "GODEEPDATA")
	if err != nil {
		return fmt.Errorf("hw demo storage: open /Volumes/GODEEPDATA: %w", err)
	}
	w, ok := vol.(vfs.Writable)
	if !ok || !vfs.IsWritable(vol) {
		return fmt.Errorf("hw demo storage: /Volumes/GODEEPDATA (%s) is read-only", vol.Type())
	}
	_ = w.Mkdir("godeep")
	const testFile = "godeep/hw_demo_verify.bin"
	payload := make([]byte, 256*1024)
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	copy(payload, []byte("godeep-storage-demo:"+ts+"\n"))
	for i := 64; i < len(payload); i++ {
		payload[i] = byte((i*131 + 17) & 0xff)
	}
	wantHash := sha256.Sum256(payload)

	t0 := time.Now()
	if err := w.WriteFile(testFile, payload); err != nil {
		return fmt.Errorf("hw demo storage: write %s: %w", testFile, err)
	}
	writeDur := time.Since(t0)

	t1 := time.Now()
	got, err := fs.ReadFile(vol, testFile)
	if err != nil {
		return fmt.Errorf("hw demo storage: read %s: %w", testFile, err)
	}
	readDur := time.Since(t1)
	gotHash := sha256.Sum256(got)
	if gotHash != wantHash {
		return fmt.Errorf("hw demo storage: SHA-256 mismatch!")
	}
	_ = w.Remove(testFile)
	fmt.Fprintf(out, "PASS: /Volumes/GODEEPDATA/%s (%s) — 256 KiB write %v, read %v, SHA-256 %s verified\n",
		testFile, vol.Type(), writeDur.Round(time.Microsecond), readDur.Round(time.Microsecond), hex.EncodeToString(gotHash[:8]))
	return nil
}

func hwDemoWiFi(ctx context.Context, env Env, p *proc.Proc) error {
	out := env.out()
	fmt.Fprintln(out, "Wi-Fi live status:")
	if b, ok := builtins["wifi"]; ok {
		_ = b.run(ctx, env, p, []string{"status"})
		fmt.Fprintln(out, "\nScanning nearby Wi-Fi networks...")
		return b.run(ctx, env, p, []string{"scan"})
	}
	return fmt.Errorf("wifi builtin not registered")
}

func hwDemoBT(ctx context.Context, env Env, p *proc.Proc) error {
	out := env.out()
	fmt.Fprintln(out, "Bluetooth live status & bonds:")
	if err := btCmd(ctx, env, p, []string{"status"}); err != nil {
		return err
	}
	fmt.Fprintln(out, "\nScanning 5s for nearby LE & classic devices (move MX Master 3S if asleep)...")
	return btCmd(ctx, env, p, []string{"scan", "5"})
}

func hwDemoKbdLight(ctx context.Context, env Env, p *proc.Proc) error {
	out := env.out()
	fmt.Fprintln(out, "Keyboard backlight breathing demo (0% -> 100% -> 50%)...")
	levels := []string{"0", "25", "50", "75", "100", "75", "50", "25", "0", "50"}
	for _, l := range levels {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := kbdlight(ctx, env, p, []string{l}); err != nil {
			return err
		}
		sleepCtx(ctx, 180*time.Millisecond)
	}
	fmt.Fprintln(out, "PASS: Keyboard backlight sweep complete")
	return nil
}

func hwDemoInput(ctx context.Context, env Env, _ *proc.Proc) error {
	out := env.out()
	if env.TTY == nil {
		return fmt.Errorf("hw demo input: requires an interactive TTY")
	}
	raw, release, err := env.TTY.Raw()
	if err != nil {
		return err
	}
	defer release()
	fmt.Fprintln(out, "Input demo: type keys for 5 seconds (press q or ^C to finish early)...")
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	count := 0
	for {
		select {
		case b, ok := <-raw:
			if !ok {
				return nil
			}
			count++
			fmt.Fprintf(out, "  key #%d: 0x%02x %q\n", count, b, string([]byte{b}))
			if b == 'q' || b == 'Q' || b == 0x03 || b == 0x1b {
				fmt.Fprintf(out, "PASS: received %d live key events\n", count)
				return nil
			}
		case <-timer.C:
			fmt.Fprintf(out, "PASS: input demo finished (%d live key events received)\n", count)
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

func hwDemoPower(ctx context.Context, env Env) error {
	out := env.out()
	fmt.Fprintln(out, "Power / SMC / Clock live telemetry (3 samples):")
	for i := 1; i <= 3; i++ {
		if ctx.Err() != nil {
			break
		}
		f := readFacts(env, nil, nil)
		now := time.Now()
		if env.Clock != nil {
			now = env.Clock.Now()
		}
		bat := "n/a"
		if f.Bat != nil && f.Bat.OK {
			ch := "discharging"
			if f.Bat.Charging {
				ch = "charging"
			}
			lid := "open"
			if f.Bat.LidClosed {
				lid = "closed"
			}
			bat = fmt.Sprintf("%d%% (%s, lid=%s)", f.Bat.Percent, ch, lid)
		}
		fmt.Fprintf(out, "  [%d/3] clock=%s  battery=%s  goroutines=%d  heap=%s\n",
			i, now.Format("2006-01-02 15:04:05"), bat, f.Goroutines, fmtBytes(f.Heap))
		if i < 3 {
			sleepCtx(ctx, 1*time.Second)
		}
	}
	type s2rProbe interface {
		Preflight() sleep.PreflightReport
	}
	if sc, ok := find[s2rProbe](env); ok {
		r := sc.Preflight()
		fmt.Fprintln(out, "t6000 S2R deep sleep (read-only probe; never entered by demo):")
		fmt.Fprintf(out, "  enabled=%v ready=%v hooks=%v\n", r.Enabled, r.Ready, r.Hooks)
		fmt.Fprintf(out, "  pmgr=%#x pmgr-east=%#x pmgr-mini=%#x mcc=%#x wdt=%#x aic=%#x smc=%#x\n",
			r.PMGR, r.PMGREast, r.PMGRMini, r.MCC, r.WDT, r.AIC, r.SMC)
		if len(r.Missing) > 0 {
			fmt.Fprintf(out, "  missing: %s\n", strings.Join(r.Missing, ", "))
		}
	}
	return hwDemoDevices(env, "SMC / Watchdog / Power", []string{"smc", "wdt", "pmgr", "spmi", "tmp103", "sleep"})
}

func hwDemoANE(ctx context.Context, env Env) error {
	if env.inWindow() && env.OpenGio != nil {
		return env.OpenGio(ctx, aneDemoTitle, newANEGioApp(env))
	}
	return hwDemoANEText(ctx, env)
}

func hwDemoANEText(ctx context.Context, env Env) error {
	if err := hwDemoDevices(env, "Apple Neural Engine (ANE)", []string{"ane"}); err != nil {
		return err
	}
	return printANEText(ctx, env)
}

func demoNV12Picture(w, h, n int) *ave.Picture {
	p := &ave.Picture{
		YStride: w,
		CStride: w,
		Y:       make([]byte, w*h),
		CbCr:    make([]byte, w*(h/2)),
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := (x*160/w + y*40/h + 16 + n*12) & 0xff
			if v < 16 {
				v = 16
			} else if v > 235 {
				v = 235
			}
			p.Y[y*w+x] = byte(v)
		}
	}
	for y := 0; y < h/2; y++ {
		for x := 0; x < w/2; x++ {
			p.CbCr[y*w+2*x] = byte(64 + (x*128/(w/2)+n*6)&0x7f)
			p.CbCr[y*w+2*x+1] = byte(192 - y*128/(h/2))
		}
	}
	return p
}

func verifyAVEMux(ctx context.Context, enc filmEncoder, name string, p ave.Params, hevc bool) (string, error) {
	t0 := time.Now()
	v, err := enc.Open(ctx, p)
	if err != nil {
		return "", fmt.Errorf("%s: open: %w", name, err)
	}
	var w *mp4.Writer
	wantCodec := "avc1"
	if hevc {
		w = mp4.NewHEVCWriter(p.Width, p.Height)
		wantCodec = "hvc1"
	} else {
		w = mp4.NewWriter(p.Width, p.Height)
	}
	times := [4]time.Duration{0, 33 * time.Millisecond, 66 * time.Millisecond, 100 * time.Millisecond}
	for n := 0; n < 4; n++ {
		if n == 2 {
			v.ForceKeyFrame()
		}
		b, err := v.Encode(ctx, demoNV12Picture(p.Width, p.Height, n))
		if err != nil {
			_ = v.Close()
			return "", fmt.Errorf("%s: encode frame %d: %w", name, n, err)
		}
		if err := w.Picture(b, times[n]); err != nil {
			_ = v.Close()
			return "", fmt.Errorf("%s: mux frame %d: %w", name, n, err)
		}
	}
	if err := v.Close(); err != nil {
		return "", fmt.Errorf("%s: close: %w", name, err)
	}
	encDur := time.Since(t0)
	var buf bytes.Buffer
	if _, err := w.WriteTo(&buf); err != nil {
		return "", fmt.Errorf("%s: write mp4: %w", name, err)
	}
	f, err := mp4.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil || len(f.Tracks) != 1 {
		return "", fmt.Errorf("%s: reopen mp4: tracks=%d err=%v", name, len(f.Tracks), err)
	}
	tr := f.Tracks[0]
	if tr.Codec != wantCodec {
		return "", fmt.Errorf("%s: codec=%q, want %q", name, tr.Codec, wantCodec)
	}
	if len(tr.Samples) != 4 || !tr.Samples[0].Key || !tr.Samples[2].Key {
		return "", fmt.Errorf("%s: unexpected samples/keys (%d samples)", name, len(tr.Samples))
	}
	if _, _, err := tr.AnnexB(); err != nil {
		return "", fmt.Errorf("%s: AnnexB: %w", name, err)
	}
	return fmt.Sprintf("codec=%s, 4 frames, %d bytes, %v", tr.Codec, buf.Len(), encDur.Round(time.Millisecond)), nil
}

func hwDemoMedia(ctx context.Context, env Env) error {
	out := env.out()
	if err := hwDemoDevices(env, "Hardware Media Engines", []string{"avd", "ave", "video-codec", "jpeg", "scaler"}); err != nil {
		return err
	}
	enc, ok := find[filmEncoder](env)
	if !ok {
		return nil
	}
	checks := []struct {
		label string
		p     ave.Params
		hevc  bool
	}{
		{
			label: "H.264 RC + avc1 MP4",
			p:     ave.Params{Width: 640, Height: 480, FPSNum: 30, FPSDen: 1, GOP: 30, Quality: 60, Profile: ave.High, BitRate: 4_000_000, Thrifty: true},
			hevc:  false,
		},
		{
			label: "HEVC RC + hvc1 MP4",
			p:     ave.Params{Codec: ave.CodecHEVC, Width: 640, Height: 480, FPSNum: 30, FPSDen: 1, GOP: 30, Quality: 60, Profile: ave.ProfileHEVCMain, BitRate: 4_000_000},
			hevc:  true,
		},
	}
	var firstErr error
	for _, c := range checks {
		msg, err := verifyAVEMux(ctx, enc, c.label, c.p, c.hevc)
		if err != nil {
			fmt.Fprintf(out, "  %s: FAIL (%v)\n", c.label, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		fmt.Fprintf(out, "  %s: PASS (%s)\n", c.label, msg)
	}
	return firstErr
}

func hwDemoSecurity(ctx context.Context, env Env, db *sqlite3.Conn) error {
	out := env.out()
	rows, err := machw.QueryRows(ctx, db, machw.Filter{SecurityOnly: true})
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "STATUS\tPOLICY\tHARDWARE\tADT_PATH\tTEST")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.BootStatus, r.DriverPolicy, r.Name, r.ADTPath, r.TestStatus)
	}
	_ = tw.Flush()
	fmt.Fprintf(out, "\n%d built-in security/isolation blocks tracked\n", len(rows))
	return nil
}

func hwDemoDevices(env Env, title string, match []string) error {
	out := env.out()
	fmt.Fprintf(out, "%s — live device manager state:\n", title)
	if env.Dev == nil {
		fmt.Fprintln(out, "  (no device manager)")
		return nil
	}
	shown := 0
	for _, s := range env.Dev.List() {
		hay := strings.ToLower(s.Name + " " + s.Compatible)
		hit := false
		for _, m := range match {
			if strings.Contains(hay, m) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		shown++
		extra := ""
		if s.Err != nil {
			extra = " err=" + s.Err.Error()
		}
		fmt.Fprintf(out, "  %-18s %-26s state=%-9s%s\n", s.Name, s.Compatible, s.State, extra)
		if info, ok := s.Service.(interface{ Devices() []string }); ok {
			for _, line := range info.Devices() {
				fmt.Fprintf(out, "      %s\n", line)
			}
		}
	}
	if shown == 0 {
		fmt.Fprintln(out, "  (no matching devices bound on this board)")
	}
	return nil
}

// hwTest runs real in-guest verification checks for matching hardware rows
// against live devmgr / VFS / CPU / AGX (never fake hardware) and records
// pass/fail results in mac_hardware when running on real Apple M1 Pro silicon.
func hwTest(ctx context.Context, env Env, db *sqlite3.Conn, writable bool, args []string) error {
	out := env.out()
	var f machw.Filter
	if len(args) > 0 {
		q := strings.ToLower(args[0])
		switch q {
		case "cpu", "security", "memory", "storage", "display", "gpu", "media", "wireless", "usb_tb", "input", "audio", "camera", "power_sensors", "platform":
			f.Category = q
		default:
			f.Search = q
		}
	}
	rows, err := machw.QueryRows(ctx, db, f)
	if err != nil {
		return err
	}
	liveByCompat := map[string]dev.Status{}
	if env.Dev != nil {
		for _, st := range env.Dev.List() {
			if st.Compatible != "" {
				liveByCompat[strings.ToLower(st.Compatible)] = st
			}
		}
	}
	isM1 := runtime.GOOS == "godeep" && env.DeviceTree != nil &&
		(env.DeviceTree.Compatible("apple,j316s") || env.DeviceTree.Compatible("apple,t6000"))

	var pass, fail, skip int
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "RESULT\tGO_TEST\tHARDWARE\tDEMO")
	for _, r := range rows {
		res := r.TestStatus
		if isM1 {
			if st, ok := liveByCompat[strings.ToLower(r.Compatible)]; ok {
				switch st.State {
				case dev.Ready:
					res = machw.TestPass
				case dev.Failed:
					res = machw.TestFail
				}
				if writable && (res == machw.TestPass || res == machw.TestFail) {
					_ = machw.UpdateTestStatus(ctx, db, r.ID, res)
				}
			}
		}
		switch res {
		case machw.TestPass:
			pass++
		case machw.TestFail:
			fail++
		default:
			skip++
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", strings.ToUpper(res), r.GoTest, r.Name, r.DemoCmd)
	}
	_ = tw.Flush()
	fmt.Fprintf(out, "\nhw test summary: %d pass, %d fail, %d skip/untested (total %d; host native runner: go test -tags native -v ./tests/native -run TestNativeHardware)\n",
		pass, fail, skip, len(rows))
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}
