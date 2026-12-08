package sh

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/pkg/gooutside"
	"godeep/pkg/settings"
)

func TestGoShareShellCommand(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	makeNode := func(name string) (*gooutside.ShareService, *vfs.NS, vfs.Volume) {
		ns := vfs.New(ctx, nil)
		vol := memfs.New("GODEEPDATA")
		ns.Mount("GODEEPDATA", vol)
		svc, err := gooutside.NewShareService(ctx, gooutside.ShareOptions{
			FS:               ns,
			OpenStore:        func(context.Context) (*settings.Store, error) { return settings.Open(vol), nil },
			DeviceName:       name,
			ListenPort:       -1,
			DiscoveryPort:    -1,
			DisableTailscale: true,
			AcceptTimeout:    5 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = svc.Run(ctx) }()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if svc.Status(ctx).ListenPort > 0 {
				return svc, ns, vol
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s did not bind port", name)
		return nil, nil, nil
	}

	rx, rxNS, _ := makeNode("Win11")
	tx, txNS, txVol := makeNode("Mac")
	if err := txVol.(vfs.Writable).WriteFile("photo.jpg", []byte("jpegdata")); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	txEnv := Env{FS: txNS, GoShare: tx, Out: &out}
	rxEnv := Env{FS: rxNS, GoShare: rx, Out: &out}

	if err := goshareCmd(ctx, rxEnv, nil, []string{"name", "Win11-Station"}); err != nil {
		t.Fatal(err)
	}
	if err := goshareCmd(ctx, rxEnv, nil, []string{"inbox", "GODEEPDATA:/shots"}); err != nil {
		t.Fatal(err)
	}
	if err := goshareCmd(ctx, rxEnv, nil, []string{"tailscale-trust", "off"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := goshareCmd(ctx, rxEnv, nil, []string{"status"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte("Win11-Station")) || !bytes.Contains(out.Bytes(), []byte("GODEEPDATA:/shots")) {
		t.Fatalf("unexpected status output:\n%s", out.String())
	}

	rxAddr := fmt.Sprintf("127.0.0.1:%d", rx.Status(ctx).ListenPort)
	rxEvents := rx.Subscribe(ctx)
	sendErr := make(chan error, 1)
	go func() {
		var sendOut bytes.Buffer
		e := Env{FS: txNS, GoShare: tx, Out: &sendOut}
		sendErr <- goshareCmd(ctx, e, nil, []string{"send", rxAddr, "GODEEPDATA:/photo.jpg"})
	}()

	var offerID string
	deadline := time.Now().Add(5 * time.Second)
	for offerID == "" && time.Now().Before(deadline) {
		select {
		case ev := <-rxEvents:
			if ev.Kind == "offer" && ev.Transfer != nil {
				offerID = ev.Transfer.ID
			}
		case <-time.After(15 * time.Millisecond):
		}
	}
	if offerID == "" {
		t.Fatal("expected pending offer")
	}

	out.Reset()
	if err := goshareCmd(ctx, rxEnv, nil, []string{"pending"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte(offerID)) {
		t.Fatalf("pending output missing %s:\n%s", offerID, out.String())
	}

	if err := goshareCmd(ctx, rxEnv, nil, []string{"trust", offerID}); err != nil {
		t.Fatal(err)
	}
	if err := <-sendErr; err != nil {
		t.Fatalf("goshare send: %v", err)
	}

	out.Reset()
	if err := goshareCmd(ctx, rxEnv, nil, []string{"trusted"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte(tx.Status(ctx).ID)) {
		t.Fatalf("trusted output missing sender:\n%s", out.String())
	}
	_ = txEnv
}
