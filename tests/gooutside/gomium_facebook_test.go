//go:build gooutside

package gooutside_live

import (
	"bytes"
	"context"
	"image/jpeg"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"godeep/pkg/gooutside"
)

// TestNativeGomiumFacebook launches Gomium on the live native godeep desktop,
// navigates to https://www.facebook.com, waits for it to render, captures a
// real screenshot via GoOutside, and saves it to bin/gooutside/facebook-gomium.jpg.
//
//	go test -tags gooutside -v -count=1 -timeout 2m -run TestNativeGomiumFacebook ./tests/gooutside/
func TestNativeGomiumFacebook(t *testing.T) {
	addrs := nativeCandidates(t)
	var (
		cl   *gooutside.Client
		pc   net.PacketConn
		addr string
	)
	for _, a := range addrs {
		p, err := net.ListenPacket("udp", ":0")
		if err != nil {
			t.Fatalf("listen udp: %v", err)
		}
		dctx, dcancel := context.WithTimeout(context.Background(), 8*time.Second)
		c, err := gooutside.Dial(dctx, p, a)
		dcancel()
		if err != nil {
			p.Close()
			t.Logf("%s: %v", a, err)
			continue
		}
		cl, pc, addr = c, p, a
		break
	}
	if cl == nil {
		t.Fatalf("not connected to native godeep (tried %v)", addrs)
	}
	defer func() {
		cl.Close()
		pc.Close()
	}()
	t.Logf("connected to native godeep at %s", addr)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// Ensure a desktop terminal is open and focused so `gomium` opens a Gio window.
	stateOut, err := cl.Exec(ctx, "look state")
	if err != nil {
		t.Fatalf("look state: %v", err)
	}
	if !strings.Contains(string(stateOut), "term") {
		if _, err := cl.Exec(ctx, "look key super+enter"); err != nil {
			t.Fatalf("open terminal: %v", err)
		}
		time.Sleep(1 * time.Second)
	}

	// Launch Gomium to facebook.com from the desktop terminal.
	if _, err := cl.Exec(ctx, `look type "gomium https://www.facebook.com\n"`); err != nil {
		t.Fatalf("launch gomium: %v", err)
	}

	// Wait until Gomium window appears in `look state`.
	deadline := time.Now().Add(15 * time.Second)
	sawGomium := false
	for time.Now().Before(deadline) {
		out, err := cl.Exec(ctx, "look state")
		if err == nil && strings.Contains(strings.ToLower(string(out)), "gomium") {
			sawGomium = true
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !sawGomium {
		t.Log("warning: Gomium window not detected in look state within 15s; capturing screen anyway")
	} else {
		// Fullscreen Gomium so Facebook renders its wide desktop 2-column layout (with QR code).
		_, _ = cl.Exec(ctx, "look key super+ctrl+f")
	}

	// Give Facebook time to load JS, stylesheets, images, and render the QR canvas.
	time.Sleep(10 * time.Second)

	frame, err := cl.Frame(ctx)
	if err != nil {
		t.Fatalf("cl.Frame: %v", err)
	}
	img, err := jpeg.Decode(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("decode framebuffer jpeg (%d bytes): %v", len(frame), err)
	}

	outDir := filepath.Join("..", "..", "bin", "gooutside")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}
	outPath := filepath.Join(outDir, "facebook-gomium.jpg")
	if err := os.WriteFile(outPath, frame, 0o644); err != nil {
		t.Fatalf("write %s: %v", outPath, err)
	}
	absPath, _ := filepath.Abs(outPath)
	t.Logf("saved live Gomium Facebook screenshot (%dx%d, %d bytes): %s",
		img.Bounds().Dx(), img.Bounds().Dy(), len(frame), absPath)
}
