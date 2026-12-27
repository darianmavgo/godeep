package godev

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"godeep/pkg/goboot/netslot"
	"godeep/pkg/gooutside"
)

const defaultGoDeepBootSpec = "dbd76c1b-2935-4bfa-8368-5ae92759252d;godeep/latest/Image.gz;-;-"

// parseMultibootTargets parses a comma-separated list of multi-boot targets
// ("godeep", "omarchy", "macos"). Empty input defaults to ["godeep"].
func parseMultibootTargets(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{"godeep"}, nil
	}
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		t := strings.ToLower(strings.TrimSpace(part))
		if t == "" {
			continue
		}
		switch t {
		case "godeep", "omarchy", "macos":
		default:
			return nil, fmt.Errorf("unknown multiboot target %q (want godeep, omarchy, or macos)", part)
		}
		if !seen[t] {
			out = append(out, t)
			seen[t] = true
		}
	}
	if len(out) == 0 {
		return []string{"godeep"}, nil
	}
	return out, nil
}

// progressTargetForDevice maps known multi-boot/dev loop targets to their
// canonical (driver, capability) row in docs/progress.db.
func progressTargetForDevice(device, tests string) (driver, capability string) {
	switch strings.ToLower(strings.TrimSpace(device)) {
	case "godeep", "try_once":
		return "goboot", "try_once one-shot candidate boot with auto-fallback"
	case "omarchy":
		return "goboot", "direct Linux & Omarchy boot menu"
	case "macos":
		return "cmd/goboot", "macOS direct boot"
	default:
		return "", ""
	}
}

// buildProgressSetArgs constructs arguments for `godev progress set`.
// --native is ONLY recorded when status == "PASS".
func buildProgressSetArgs(driver, capability, agent, status, notes string, bootAt time.Time) []string {
	args := []string{"set", driver, capability, "--agent", agent}
	if status == "PASS" {
		args = append(args, "--native", bootAt.Format("2006-01-02 15:04"))
	}
	args = append(args, "--notes", notes)
	return args
}

// recordBootProgress updates docs/progress.db and regenerates docs/Progress.md.
func recordBootProgress(r *Run, driver, capability, status, notes string, bootAt time.Time) error {
	if r.On("NO_PROGRESS") || driver == "" || capability == "" {
		return nil
	}
	agent := strings.TrimSpace(r.V("AGENT"))
	if agent == "" {
		agent = strings.TrimSpace(os.Getenv("GODEV_AGENT"))
	}
	if agent == "" {
		agent = "gemini"
	}
	if err := progressDBCmd(r, buildProgressSetArgs(driver, capability, agent, status, notes, bootAt)); err != nil {
		return err
	}
	return progressDBCmd(r, []string{"md"})
}

// splitHWLoopArgs separates inline UPPER_NAME=value variable assignments from
// positional arguments so `godev hwloop remote|multiboot ... IMAGE=...` works
// even though addArgs forwards trailing tokens in args rather than r.vars.args.
func splitHWLoopArgs(args []string) (pos []string, kv []string) {
	for _, a := range args {
		k, v, ok := strings.Cut(a, "=")
		if ok && isUpperVarName(k) {
			kv = append(kv, k, v)
			continue
		}
		pos = append(pos, a)
	}
	return pos, kv
}

func isUpperVarName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isUpper := c >= 'A' && c <= 'Z'
		isDigit := c >= '0' && c <= '9'
		if !isUpper && !isDigit && c != '_' {
			return false
		}
		if i == 0 && isDigit {
			return false
		}
	}
	return true
}

// hwloopRemote runs an unattended native M1 Pro test boot directly from
// Windows 11 or macOS against a Mac booted into GoDeep (zero Omarchy needed):
//
//  1. Acquire the exclusive applem1 lease.
//  2. Build bin/godeep-arm64/godeep-applem1.img (unless IMAGE= is provided).
//  3. Upload gzipped candidate to GODEEPDATA:/godeep/try/Image.gz over GoOutside.
//  4. Write GODEEPDATA:/godeep/try_once with godeep.hwtest=<Tests> bootargs.
//  5. Reboot the Mac: GoBoot consumes try_once before entering the candidate,
//     the candidate runs selftest and reboots (or watchdog resets), and GoBoot
//     automatically returns to the known-good stable GoDeep slot.
//  6. Wait for the Mac to return on GoOutside, fetch GODEEPDATA:/godeep/log.txt
//     and console.txt, and grade PASS / FAIL / HUNG / NOLOG.
//  7. Update docs/progress.db and regenerate docs/Progress.md when mapped.
func hwloopRemote(r *Run, args []string) error {
	var kv []string
	args, kv = splitHWLoopArgs(args)
	if len(kv) > 0 {
		r = r.With(kv...)
	}
	if len(args) < 3 {
		return errors.New("usage: godev hwloop remote ADDR|usb DEVICE TestA,TestB [LIMIT seconds]")
	}
	addr := normalizeRemoteGoOutsideAddr(args[0])
	device := args[1]
	tests := args[2]
	limitSec := 120
	if len(args) > 3 {
		if d, err := time.ParseDuration(args[3] + "s"); err == nil && d > 0 {
			limitSec = int(d.Seconds())
		}
	}

	leaseTTL := time.Duration(limitSec)*time.Second + 5*time.Minute
	if leaseTTL < DefaultLeaseTTL {
		leaseTTL = DefaultLeaseTTL
	}
	lease, err := AcquireLease(r.ctx, "", LeaseOptions{
		Resource: hwloopLeaseResource,
		Task:     fmt.Sprintf("remote hwloop %s (%s)", device, tests),
		TTL:      leaseTTL,
	})
	if err != nil {
		return err
	}
	defer lease.Release()

	return runGoDeepTryOnce(r, addr, device, tests, limitSec)
}

func runGoDeepTryOnce(r *Run, addr, device, tests string, limitSec int) error {
	imgPath := strings.TrimSpace(r.V("IMAGE"))
	if imgPath == "" {
		if err := r.With("BOARD", "applem1").Do("image"); err != nil {
			return fmt.Errorf("hwloop remote: build applem1 image: %w", err)
		}
		imgPath = r.Path(r.imagePath("applem1"))
	}
	rawImg, err := os.ReadFile(imgPath)
	if err != nil {
		return fmt.Errorf("hwloop remote: read %s: %w", imgPath, err)
	}
	gzImg, rawSize, err := gooutside.GzipImage(rawImg)
	if err != nil {
		return fmt.Errorf("hwloop remote: gzip image: %w", err)
	}

	bootAt := time.Now()
	bootID := fmt.Sprintf("%s-%d", device, bootAt.Unix())
	bootArgs := fmt.Sprintf("godeep.hwtest=%s godeep.hwtest.id=%s godeep.hwtest.limit=%d", tests, bootID, limitSec)
	if extra := strings.TrimSpace(r.V("BOOTARGS")); extra != "" {
		bootArgs += " " + extra
	}
	tryBytes := netslot.FormatTryOnce(netslot.TryOnce{
		Part:     "GODEEPDATA",
		Image:    netslot.TryImageRel,
		BootArgs: bootArgs,
	})

	fmt.Printf("hwloop remote: dialing %s (id=%s, tests=%s, limit=%ds)\n", addr, bootID, tests, limitSec)
	cl, cleanup, err := dialRemoteGoOutside(r.ctx, addr)
	if err != nil {
		return fmt.Errorf("hwloop remote: dial %s: %w", addr, err)
	}

	fmt.Printf("hwloop remote: uploading %d bytes (%d raw) -> GODEEPDATA:/%s\n", len(gzImg), rawSize, netslot.TryImageRel)
	if err := cl.Put(r.ctx, "GODEEPDATA:/"+netslot.TryImageRel, bytes.NewReader(gzImg), int64(len(gzImg))); err != nil {
		cleanup()
		return fmt.Errorf("hwloop remote: upload candidate image: %w", err)
	}
	if err := cl.Put(r.ctx, "GODEEPDATA:/"+netslot.TryOnceRel, bytes.NewReader(tryBytes), int64(len(tryBytes))); err != nil {
		cleanup()
		return fmt.Errorf("hwloop remote: write try_once: %w", err)
	}
	fmt.Printf("hwloop remote: rebooting %s into one-shot candidate...\n", addr)
	cl.Reboot(r.ctx)
	cleanup()

	// Wait briefly for the Mac to actually go down before polling for return.
	select {
	case <-r.ctx.Done():
		return r.ctx.Err()
	case <-time.After(15 * time.Second):
	}

	waitBudget := time.Duration(limitSec+180) * time.Second
	deadline := time.Now().Add(waitBudget)
	fmt.Printf("hwloop remote: waiting up to %s for Mac to return in stable GoDeep...\n", waitBudget)

	var retCl *gooutside.Client
	var retCleanup func()
	banner := hwtestBanner(bootID)
	for time.Now().Before(deadline) {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		dctx, dcancel := context.WithTimeout(r.ctx, 5*time.Second)
		c, cu, derr := dialRemoteGoOutside(dctx, addr)
		dcancel()
		if derr == nil {
			// Verify the candidate boot actually ran by checking log.prev.txt
			// (logd rotates the previous boot's log.txt -> log.prev.txt on boot),
			// log.txt, and console.txt for bootID.
			lctx, lcancel := context.WithTimeout(r.ctx, 10*time.Second)
			prevOut, _ := c.Exec(lctx, "cat /Volumes/GODEEPDATA/godeep/log.prev.txt")
			curOut, _ := c.Exec(lctx, "cat /Volumes/GODEEPDATA/godeep/log.txt")
			conOut, _ := c.Exec(lctx, "cat /Volumes/GODEEPDATA/godeep/console.txt")
			lcancel()
			if strings.Contains(string(prevOut), banner) || strings.Contains(string(curOut), banner) || strings.Contains(string(conOut), banner) {
				retCl, retCleanup = c, cu
				break
			}
			// Could still be booting/restarting; close and retry if we just caught the old session.
			cu()
		}
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-time.After(4 * time.Second):
		}
	}
	if retCl == nil {
		status, result := "NOLOG", fmt.Sprintf("timed out after %s waiting for %s", waitBudget, addr)
		recordHWProgress(r, device, tests, bootID, status, result, bootAt)
		return fmt.Errorf("hwloop remote: timed out after %s waiting for %s (id=%s)", waitBudget, addr, bootID)
	}
	defer retCleanup()

	prevLogBytes, _ := retCl.Exec(r.ctx, "cat /Volumes/GODEEPDATA/godeep/log.prev.txt")
	logBytes, _ := retCl.Exec(r.ctx, "cat /Volumes/GODEEPDATA/godeep/log.txt")
	consoleBytes, _ := retCl.Exec(r.ctx, "cat /Volumes/GODEEPDATA/godeep/console.txt")
	candLog := string(logBytes)
	if strings.Contains(string(prevLogBytes), banner) {
		candLog = string(prevLogBytes)
	}
	status, result := gradeHWTest(wholeLog(candLog, string(consoleBytes), bootID), bootID, strings.Split(tests, ","))
	fmt.Printf("hwloop remote [%s] %s: %s — %s\n", bootID, device, status, result)
	recordHWProgress(r, device, tests, bootID, status, result, bootAt)
	if status != "PASS" {
		return fmt.Errorf("hwloop remote %s: %s: %s", device, status, result)
	}
	return nil
}

func recordHWProgress(r *Run, device, tests, bootID, status, result string, bootAt time.Time) {
	driver := strings.TrimSpace(r.V("PROGRESS_DRIVER"))
	capName := strings.TrimSpace(r.V("PROGRESS_CAP"))
	if driver == "" || capName == "" {
		driver, capName = progressTargetForDevice(device, tests)
	}
	notes := fmt.Sprintf("boot %s (%s): %s", bootID, tests, result)
	if err := recordBootProgress(r, driver, capName, status, notes, bootAt); err != nil {
		fmt.Fprintf(os.Stderr, "hwloop: progress update failed (%s / %s): %v\n", driver, capName, err)
	}
}

type multibootRow struct {
	target string
	status string
	notes  string
}

// hwloopMultiboot runs a multi-OS native boot cycle across GoDeep, Omarchy,
// and/or macOS from Windows 11 or macOS, updating docs/progress.db and
// regenerating docs/Progress.md after each target boot.
func hwloopMultiboot(r *Run, args []string) error {
	var kv []string
	args, kv = splitHWLoopArgs(args)
	if len(kv) > 0 {
		r = r.With(kv...)
	}
	if len(args) < 1 {
		return errors.New("usage: godev hwloop multiboot ADDR|usb [godeep,omarchy,macos]")
	}
	addr := normalizeRemoteGoOutsideAddr(args[0])
	rawTargets := "godeep"
	if len(args) > 1 {
		rawTargets = args[1]
	}
	targets, err := parseMultibootTargets(rawTargets)
	if err != nil {
		return err
	}
	tests := strings.TrimSpace(r.V("TESTS"))
	if tests == "" {
		tests = "TestSMP,TestAIC"
	}
	limitSec := 120
	if l := strings.TrimSpace(r.V("LIMIT")); l != "" {
		if d, perr := time.ParseDuration(l + "s"); perr == nil && d > 0 {
			limitSec = int(d.Seconds())
		}
	}

	leaseTTL := time.Duration(len(targets)*(limitSec+240))*time.Second + 5*time.Minute
	if leaseTTL < DefaultLeaseTTL {
		leaseTTL = DefaultLeaseTTL
	}
	lease, err := AcquireLease(r.ctx, "", LeaseOptions{
		Resource: hwloopLeaseResource,
		Task:     fmt.Sprintf("multiboot %s", strings.Join(targets, ",")),
		TTL:      leaseTTL,
	})
	if err != nil {
		return err
	}
	defer lease.Release()

	if r.On("DEPLOY_GOBOOT") {
		fmt.Println("hwloop multiboot: building & deploying GoBoot latest.bin...")
		if err := deployGoBootLatest(r, addr); err != nil {
			return fmt.Errorf("hwloop multiboot: deploy goboot: %w", err)
		}
	}

	var rows []multibootRow
	var firstErr error
	for _, target := range targets {
		fmt.Printf("\n=== multiboot target: %s ===\n", target)
		var row multibootRow
		var terr error
		if target == "godeep" {
			terr = runGoDeepTryOnce(r, addr, "godeep", tests, limitSec)
			if terr == nil {
				row = multibootRow{target: target, status: "PASS", notes: tests}
			} else {
				row = multibootRow{target: target, status: "FAIL", notes: terr.Error()}
			}
		} else {
			row, terr = runEntryTryOnce(r, addr, target)
		}
		rows = append(rows, row)
		if terr != nil && firstErr == nil {
			firstErr = terr
		}
	}

	fmt.Println("\n=== multiboot summary ===")
	fmt.Printf("%-10s %-8s %s\n", "TARGET", "STATUS", "NOTES")
	for _, row := range rows {
		fmt.Printf("%-10s %-8s %s\n", row.target, row.status, row.notes)
	}
	return firstErr
}

func deployGoBootLatest(r *Run, addr string) error {
	if err := buildGoBoot(r); err != nil {
		return err
	}
	outPath := r.Path("bin/goboot/latest.bin")
	if err := r.Go(nil, "run", "./cmd/godeep", "goboot", "pack",
		"-goboot", "bin/goboot/goboot.bin",
		"-boot", defaultGoDeepBootSpec,
		"-o", outPath); err != nil {
		return err
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return err
	}
	cl, cleanup, err := dialRemoteGoOutside(r.ctx, addr)
	if err != nil {
		return err
	}
	defer cleanup()
	if err := cl.Put(r.ctx, "BOOTGODEEP1:/godeep/latest.bin", bytes.NewReader(data), int64(len(data))); err != nil {
		return err
	}
	out, err := cl.Exec(r.ctx, "slot switch latest")
	if err != nil {
		return fmt.Errorf("slot switch latest: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	fmt.Print(string(out))
	return nil
}

func runEntryTryOnce(r *Run, addr, target string) (multibootRow, error) {
	bootAt := time.Now()
	bootID := fmt.Sprintf("%s-%d", target, bootAt.Unix())
	wantUname := "Linux"
	hostVar := "OMARCHY_HOST"
	if target == "macos" {
		wantUname = "Darwin"
		hostVar = "MACOS_HOST"
	}
	sshHost := strings.TrimSpace(r.V(hostVar))
	if sshHost == "" {
		sshHost = addr
		if h, _, err := net.SplitHostPort(addr); err == nil && h != "" {
			sshHost = h
		}
	}
	sshKey := strings.TrimSpace(r.V("SSH_KEY"))
	if sshKey == "" {
		sshKey = r.Path("bin/ssh/id_ed25519")
	}

	tryBytes := netslot.FormatTryOnce(netslot.TryOnce{Entry: target})
	cl, cleanup, err := dialRemoteGoOutside(r.ctx, addr)
	if err != nil {
		notes := fmt.Sprintf("dial %s: %v", addr, err)
		recordHWProgress(r, target, "entry="+target, bootID, "NOLOG", notes, bootAt)
		return multibootRow{target: target, status: "NOLOG", notes: notes}, err
	}
	if err := cl.Put(r.ctx, "GODEEPDATA:/"+netslot.TryOnceRel, bytes.NewReader(tryBytes), int64(len(tryBytes))); err != nil {
		cleanup()
		notes := fmt.Sprintf("write try_once: %v", err)
		recordHWProgress(r, target, "entry="+target, bootID, "NOLOG", notes, bootAt)
		return multibootRow{target: target, status: "NOLOG", notes: notes}, err
	}
	fmt.Printf("hwloop multiboot: rebooting %s into entry=%s (expecting %s at %s)...\n", addr, target, wantUname, sshHost)
	cl.Reboot(r.ctx)
	cleanup()

	// Bounded backoff polling (3 rounds, doubling interval: 20s, 40s, 80s -> ~180s budget).
	intervals := []time.Duration{20 * time.Second, 40 * time.Second, 80 * time.Second}
	var lastDiag string
	for round, wait := range intervals {
		fmt.Printf("hwloop multiboot: %s poll round %d/%d (waiting %s)...\n", target, round+1, len(intervals), wait)
		select {
		case <-r.ctx.Done():
			return multibootRow{target: target, status: "NOLOG", notes: r.ctx.Err().Error()}, r.ctx.Err()
		case <-time.After(wait):
		}

		// Probe SSH for the target OS.
		unameCmd := "uname -s; uname -a"
		if target == "macos" {
			unameCmd = "uname -s; sw_vers -productVersion 2>/dev/null || uname -a"
		}
		if out, serr := probeSSH(r.ctx, sshHost, sshKey, unameCmd); serr == nil {
			text := strings.TrimSpace(out)
			if strings.HasPrefix(text, wantUname) {
				info := strings.ReplaceAll(text, "\n", " ")
				notes := fmt.Sprintf("confirmed %s via SSH (%s)", target, info)
				fmt.Printf("hwloop multiboot: %s PASS — %s\n", target, notes)
				recordHWProgress(r, target, "entry="+target, bootID, "PASS", notes, bootAt)
				// Attempt clean return reboot to GoDeep.
				rebootCmd := "sudo reboot"
				if target == "omarchy" {
					rebootCmd = "sh tools/omarchy/bootgodeep.sh -y || sudo reboot"
				}
				_, _ = probeSSH(r.ctx, sshHost, sshKey, rebootCmd)
				return multibootRow{target: target, status: "PASS", notes: notes}, nil
			}
			lastDiag = fmt.Sprintf("unexpected SSH uname: %q", text)
		} else {
			lastDiag = fmt.Sprintf("ssh %s: %v", sshHost, serr)
		}

		// Also check if GoBoot fell back to GoDeep on GoOutside.
		dctx, dcancel := context.WithTimeout(r.ctx, 5*time.Second)
		gc, gcu, gerr := dialRemoteGoOutside(dctx, addr)
		dcancel()
		if gerr == nil {
			up, _ := gc.Exec(r.ctx, "uptime")
			gcu()
			notes := fmt.Sprintf("fell back to GoDeep (%s); last SSH probe: %s", strings.TrimSpace(string(up)), lastDiag)
			fmt.Printf("hwloop multiboot: %s FAIL — %s\n", target, notes)
			recordHWProgress(r, target, "entry="+target, bootID, "FAIL", notes, bootAt)
			return multibootRow{target: target, status: "FAIL", notes: notes}, fmt.Errorf("multiboot %s: %s", target, notes)
		}
	}

	notes := fmt.Sprintf("timed out waiting for %s (%s)", target, lastDiag)
	fmt.Printf("hwloop multiboot: %s NOLOG — %s\n", target, notes)
	recordHWProgress(r, target, "entry="+target, bootID, "NOLOG", notes, bootAt)
	return multibootRow{target: target, status: "NOLOG", notes: notes}, fmt.Errorf("multiboot %s: %s", target, notes)
}

func probeSSH(ctx context.Context, host, keyPath, command string) (string, error) {
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	args := []string{
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
		"-o", "StrictHostKeyChecking=accept-new",
	}
	if keyPath != "" {
		if _, err := os.Stat(keyPath); err == nil {
			args = append(args, "-i", keyPath)
		}
	}
	args = append(args, host, command)
	out, err := exec.CommandContext(pctx, "ssh", args...).CombinedOutput()
	if err != nil {
		return string(out), err
	}
	return string(out), nil
}

func normalizeRemoteGoOutsideAddr(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.EqualFold(s, "usb") {
		return gooutside.USBAddr + ":5640"
	}
	if !strings.Contains(s, ":") {
		return s + ":5640"
	}
	return s
}

func dialRemoteGoOutside(ctx context.Context, addr string) (*gooutside.Client, func(), error) {
	pc, err := net.ListenPacket("udp", ":0")
	if err != nil {
		return nil, nil, err
	}
	var cfg gooutside.ClientConfig
	if keyPath := strings.TrimSpace(os.Getenv("GOOUTSIDE_KEY")); keyPath != "" {
		if raw, rerr := os.ReadFile(keyPath); rerr == nil {
			if priv, perr := gooutside.ParseSSHPrivateKey(raw); perr == nil {
				cfg.ClientKey = priv
			}
		}
	}
	cl, err := gooutside.DialWithConfig(ctx, pc, addr, cfg)
	if err != nil {
		_ = pc.Close()
		return nil, nil, err
	}
	cleanup := func() {
		_ = cl.Close()
		_ = pc.Close()
	}
	return cl, cleanup, nil
}
