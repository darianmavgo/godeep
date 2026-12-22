package godev

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"godeep/pkg/goboot/netslot"
	"godeep/pkg/gooutside"
)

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
func hwloopRemote(r *Run, args []string) error {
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

	bootID := fmt.Sprintf("%s-%d", device, time.Now().Unix())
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
	for time.Now().Before(deadline) {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		dctx, dcancel := context.WithTimeout(r.ctx, 5*time.Second)
		c, cu, derr := dialRemoteGoOutside(dctx, addr)
		dcancel()
		if derr == nil {
			// Verify the candidate boot actually ran by checking log.prev.txt
			// (logd rotates the previous boot's log.txt -> log.prev.txt on boot)
			// and log.txt for bootID.
			lctx, lcancel := context.WithTimeout(r.ctx, 10*time.Second)
			prevOut, _ := c.Exec(lctx, "cat /Volumes/GODEEPDATA/godeep/log.prev.txt")
			curOut, _ := c.Exec(lctx, "cat /Volumes/GODEEPDATA/godeep/log.txt")
			lcancel()
			banner := hwtestBanner(bootID)
			if strings.Contains(string(prevOut), banner) || strings.Contains(string(curOut), banner) {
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
		return fmt.Errorf("hwloop remote: timed out after %s waiting for %s (id=%s)", waitBudget, addr, bootID)
	}
	defer retCleanup()

	prevLogBytes, _ := retCl.Exec(r.ctx, "cat /Volumes/GODEEPDATA/godeep/log.prev.txt")
	logBytes, _ := retCl.Exec(r.ctx, "cat /Volumes/GODEEPDATA/godeep/log.txt")
	consoleBytes, _ := retCl.Exec(r.ctx, "cat /Volumes/GODEEPDATA/godeep/console.txt")
	candLog := string(logBytes)
	if strings.Contains(string(prevLogBytes), hwtestBanner(bootID)) {
		candLog = string(prevLogBytes)
	}
	status, result := gradeHWTest(wholeLog(candLog, string(consoleBytes), bootID), bootID, strings.Split(tests, ","))
	fmt.Printf("hwloop remote [%s] %s: %s — %s\n", bootID, device, status, result)
	if status != "PASS" {
		return fmt.Errorf("hwloop remote %s: %s: %s", device, status, result)
	}
	return nil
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
