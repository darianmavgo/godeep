package gooutside

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

func testVFSWithData(t *testing.T) (*vfs.NS, vfs.Volume) {
	t.Helper()
	ns := vfs.New(context.Background(), nil)
	dataVol := memfs.New("GODEEPDATA")
	ramVol := memfs.New("ram")
	ns.Mount("GODEEPDATA", dataVol)
	ns.Mount("ram", ramVol)
	return ns, dataVol
}

func startTestShareService(t *testing.T, name string, ns *vfs.NS, dataVol vfs.Volume, discPort int, onNotify func(string, string, string)) (*ShareService, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	openStore := func(context.Context) (*settings.Store, error) {
		return settings.Open(dataVol), nil
	}
	svc, err := NewShareService(ctx, ShareOptions{
		FS:               ns,
		OpenStore:        openStore,
		DeviceName:       name,
		ListenPort:       -1,
		DiscoveryPort:    discPort,
		DisableTailscale: true,
		AcceptTimeout:    5 * time.Second,
		OnNotify:         onNotify,
	})
	if err != nil {
		cancel()
		t.Fatalf("NewShareService(%s): %v", name, err)
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- svc.Run(ctx)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := svc.Status(ctx)
		if st.ListenPort > 0 {
			t.Cleanup(func() {
				cancel()
				<-errCh
			})
			return svc, cancel
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	t.Fatalf("ShareService(%s) never bound a listen port", name)
	return nil, nil
}

func TestRouterDialAutoPriorityAndFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Verify transport scoring order.
	r := NewDefaultRouter(nil, nil, nil)
	usb := &QUICTransport{name: "usb-quic"}
	ts := &QUICTransport{name: "tailscale-quic"}
	lan := &QUICTransport{name: "lan-quic"}
	tlsT := &TLSTransport{}

	if usb.Score(Target{Address: "169.254.15.15:5640"}) <= lan.Score(Target{Address: "169.254.15.15:5640"}) {
		t.Fatalf("expected usb-quic to outscore lan-quic for USB gadget IP")
	}
	if ts.Score(Target{Address: "100.94.4.124:5644"}) <= lan.Score(Target{Address: "100.94.4.124:5644"}) {
		t.Fatalf("expected tailscale-quic to outscore lan-quic for CGNAT Tailscale IP")
	}
	if ts.Score(Target{Address: "macbook.taild111a1.ts.net:5644"}) <= tlsT.Score(Target{Address: "macbook.taild111a1.ts.net:5644"}) {
		t.Fatalf("expected tailscale-quic to outscore https for MagicDNS name")
	}
	if lan.Score(Target{Address: "192.168.1.42:5644"}) <= tlsT.Score(Target{Address: "192.168.1.42:5644"}) {
		t.Fatalf("expected lan-quic to outscore https for LAN IP")
	}

	// Real TCP-only TLS server (no UDP socket on that port) -> Router.DialAuto falls back to "https"!
	srvID, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cliID, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tlsCfg, err := ShareServerTLSConfig(srvID)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("tcp loopback unavailable: %v", err)
	}
	defer ln.Close()

	go func() {
		_ = ServeTLS(ctx, ln, tlsCfg, nil, Handlers{
			Hello: func(_ context.Context, p PeerInfo) HelloInfo {
				return HelloInfo{ID: srvID.ID, Name: "tls-fallback-peer", Transport: p.Transport}
			},
		}, nil)
	}()

	cl, chosen, err := r.DialAuto(ctx, Target{
		Address:          ln.Addr().String(),
		HTTPFallbackAddr: ln.Addr().String(),
		TransportHint:    "https",
		ClientConfig:     ClientConfig{ClientKey: cliID.Priv, ServerKey: srvID.Pub},
	})
	if err != nil {
		t.Fatalf("DialAuto https fallback: %v", err)
	}
	defer cl.Close()
	if chosen != "https" {
		t.Fatalf("chosen transport = %q, want https", chosen)
	}
	hello, err := cl.Hello(ctx)
	if err != nil {
		t.Fatalf("Hello over https: %v", err)
	}
	if hello.Name != "tls-fallback-peer" || hello.Transport != "https" {
		t.Fatalf("Hello = %+v", hello)
	}
}

func TestGoShareEndToEndTrustDeclineCollisionAndPersistence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rxNS, rxVol := testVFSWithData(t)
	txNS, txVol := testVFSWithData(t)

	notifs := make(chan string, 8)
	rx, rxCancel := startTestShareService(t, "Win11-Dev", rxNS, rxVol, -1, func(title, body, page string) {
		notifs <- title + "|" + page + "|" + body
	})
	tx, _ := startTestShareService(t, "iPhone-Darian", txNS, txVol, -1, nil)

	rxEvents := rx.Subscribe(ctx)
	rxAddr := fmt.Sprintf("127.0.0.1:%d", rx.Status(ctx).ListenPort)

	// Prepare test photo payload on tx ram:/.
	photoBytes := make([]byte, 128<<10)
	if _, err := rand.Read(photoBytes); err != nil {
		t.Fatal(err)
	}
	if err := txVol.(vfs.Writable).WriteFile("IMG_001.JPG", photoBytes); err != nil {
		t.Fatal(err)
	}

	// 1. Untrusted send -> triggers pending offer + notification -> Respond(accept=true, trust=true).
	sendDone := make(chan error, 1)
	var tr1 ShareTransfer
	go func() {
		var err error
		tr1, err = tx.SendFiles(ctx, rxAddr, []string{"GODEEPDATA:/IMG_001.JPG"})
		sendDone <- err
	}()

	var offerID string
	deadline := time.Now().Add(5 * time.Second)
	for offerID == "" && time.Now().Before(deadline) {
		select {
		case ev := <-rxEvents:
			if ev.Kind == "offer" && ev.Transfer != nil {
				offerID = ev.Transfer.ID
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	if offerID == "" {
		t.Fatal("never received offer event")
	}
	select {
	case n := <-notifs:
		if !strings.Contains(n, "|goshare|") {
			t.Fatalf("unexpected notification %q", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected OnNotify callback for untrusted offer")
	}

	if err := rx.Respond(ctx, offerID, true, true); err != nil {
		t.Fatalf("Respond accept+trust: %v", err)
	}
	if err := <-sendDone; err != nil {
		t.Fatalf("first SendFiles failed: %v", err)
	}
	if tr1.State != "completed" || len(tr1.SavedPaths) != 1 || tr1.SavedPaths[0] != "GODEEPDATA:/goshare/IMG_001.JPG" {
		t.Fatalf("unexpected tr1: %+v", tr1)
	}
	got1, err := fs.ReadFile(rxVol, "goshare/IMG_001.JPG")
	if err != nil || !bytes.Equal(got1, photoBytes) {
		t.Fatalf("saved file mismatch: err=%v len=%d", err, len(got1))
	}

	// 2. Second send from same trusted peer auto-accepts and deduplicates filename -> IMG_001 (2).JPG.
	tr2, err := tx.SendFiles(ctx, rxAddr, []string{"GODEEPDATA:/IMG_001.JPG"})
	if err != nil {
		t.Fatalf("second SendFiles (trusted auto-accept) failed: %v", err)
	}
	if len(tr2.SavedPaths) != 1 || tr2.SavedPaths[0] != "GODEEPDATA:/goshare/IMG_001 (2).JPG" {
		t.Fatalf("expected collision rename IMG_001 (2).JPG, got %+v", tr2.SavedPaths)
	}
	got2, err := fs.ReadFile(rxVol, "goshare/IMG_001 (2).JPG")
	if err != nil || !bytes.Equal(got2, photoBytes) {
		t.Fatalf("second saved file mismatch: err=%v", err)
	}

	// 3. Restart rx on the same settings store and verify trust + config persist!
	if err := rx.SetConfig(ctx, "Win11-Renamed", "GODEEPDATA:/custom-inbox", nil); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	rxCancel()

	rx2, _ := startTestShareService(t, "", rxNS, rxVol, -1, nil)
	st2 := rx2.Status(ctx)
	if st2.Name != "Win11-Renamed" || st2.Inbox != "GODEEPDATA:/custom-inbox" {
		t.Fatalf("reloaded config = name:%q inbox:%q", st2.Name, st2.Inbox)
	}
	if len(st2.Trusted) != 1 || st2.Trusted[0].ID != tx.Status(ctx).ID {
		t.Fatalf("reloaded trusted peers = %+v", st2.Trusted)
	}

	rx2Addr := fmt.Sprintf("127.0.0.1:%d", st2.ListenPort)
	tr3, err := tx.SendFiles(ctx, rx2Addr, []string{"GODEEPDATA:/IMG_001.JPG"})
	if err != nil || len(tr3.SavedPaths) != 1 || tr3.SavedPaths[0] != "GODEEPDATA:/custom-inbox/IMG_001.JPG" {
		t.Fatalf("post-restart trusted send failed: tr=%+v err=%v", tr3, err)
	}

	// 4. Untrust peer -> next send prompts -> Decline -> no file written and sender gets error.
	if err := rx2.Untrust(ctx, tx.Status(ctx).ID); err != nil {
		t.Fatalf("Untrust: %v", err)
	}
	rx2Events := rx2.Subscribe(ctx)
	declineDone := make(chan error, 1)
	go func() {
		_, err := tx.SendFiles(ctx, rx2Addr, []string{"GODEEPDATA:/IMG_001.JPG"})
		declineDone <- err
	}()
	var offer2 string
	deadline = time.Now().Add(5 * time.Second)
	for offer2 == "" && time.Now().Before(deadline) {
		select {
		case ev := <-rx2Events:
			if ev.Kind == "offer" && ev.Transfer != nil {
				offer2 = ev.Transfer.ID
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	if offer2 == "" {
		t.Fatal("expected offer after Untrust")
	}
	if err := rx2.Respond(ctx, offer2, false, false); err != nil {
		t.Fatalf("Respond decline: %v", err)
	}
	if err := <-declineDone; err == nil {
		t.Fatal("expected declined SendFiles to return error")
	}
	if _, err := fs.Stat(rxVol, "custom-inbox/IMG_001 (2).JPG"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("declined transfer wrote a file: %v", err)
	}
}

func TestGoShareHostOSPathsAndFilenameSanitization(t *testing.T) {
	badNames := map[string]string{
		`../../evil.jpg`:            "evil.jpg",
		`C:\Users\me\dir\a:b*?.png`: "a_b__.png",
		"  hello world .jpg ":       "hello world .jpg",
	}
	for raw, want := range badNames {
		got, err := SanitizeFilename(raw)
		if err != nil || got != want {
			t.Errorf("SanitizeFilename(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, invalid := range []string{"", ".", "..", "/", `\`} {
		if _, err := SanitizeFilename(invalid); err == nil {
			t.Errorf("SanitizeFilename(%q) should fail", invalid)
		}
	}

	// Host OS file send -> Host OS inbox folder transfer.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	rxNS, rxVol := testVFSWithData(t)
	txNS, txVol := testVFSWithData(t)
	inboxDir := filepath.Join(t.TempDir(), "GoShareInbox")
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "snapshot.png")
	wantData := []byte("png-header-and-pixels-" + strings.Repeat("A", 4096))
	if err := os.WriteFile(srcFile, wantData, 0o644); err != nil {
		t.Fatal(err)
	}

	rx, _ := startTestShareService(t, "HostRx", rxNS, rxVol, -1, nil)
	tx, _ := startTestShareService(t, "HostTx", txNS, txVol, -1, nil)
	if err := rx.SetConfig(ctx, "HostRx", inboxDir, nil); err != nil {
		t.Fatal(err)
	}
	// Pre-trust tx on rx.
	txSt := tx.Status(ctx)
	if err := rx.Trust(ctx, TrustedPeer{ID: txSt.ID, Name: txSt.Name, PubKey: txSt.PubKey}); err != nil {
		t.Fatal(err)
	}

	rxAddr := fmt.Sprintf("127.0.0.1:%d", rx.Status(ctx).ListenPort)
	tr, err := tx.SendFiles(ctx, rxAddr, []string{srcFile})
	if err != nil {
		t.Fatalf("SendFiles host path: %v", err)
	}
	wantOut := filepath.Join(inboxDir, "snapshot.png")
	if len(tr.SavedPaths) != 1 || tr.SavedPaths[0] != wantOut {
		t.Fatalf("SavedPaths = %v, want [%s]", tr.SavedPaths, wantOut)
	}
	got, err := os.ReadFile(wantOut)
	if err != nil || sha256.Sum256(got) != sha256.Sum256(wantData) {
		t.Fatalf("host inbox file mismatch: err=%v", err)
	}
}

func TestGoShareLoopbackDiscovery(t *testing.T) {
	// Pick a free UDP port for isolated discovery test.
	probePC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("udp loopback unavailable: %v", err)
	}
	discPort := probePC.LocalAddr().(*net.UDPAddr).Port
	_ = probePC.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ns1, vol1 := testVFSWithData(t)
	ns2, vol2 := testVFSWithData(t)
	s1, _ := startTestShareService(t, "NodeAlpha", ns1, vol1, discPort, nil)
	s2, _ := startTestShareService(t, "NodeBeta", ns2, vol2, discPort, nil)

	deadline := time.Now().Add(6 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		s1.RefreshPeers(ctx)
		st := s1.Status(ctx)
		for _, p := range st.Peers {
			if p.Name == "NodeBeta" && p.ID == s2.Status(ctx).ID {
				found = true
				break
			}
		}
		if found {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		t.Fatalf("NodeAlpha never discovered NodeBeta on UDP port %d; peers=%+v", discPort, s1.Status(ctx).Peers)
	}
}

func TestStreamDesktopRoundTripOverQUIC(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	srvPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("udp loopback unavailable: %v", err)
	}
	defer srvPC.Close()

	inputGot := make(chan DesktopInput, 4)
	go func() {
		_ = Serve(ctx, srvPC, Handlers{
			Desktop: func(dctx context.Context, _ PeerInfo, st Stream) error {
				return ServeDesktopFrames(dctx, st, nil, func(context.Context) []byte {
					return []byte("fake-jpeg-bytes-for-wire-framing-test")
				}, func(inp DesktopInput) {
					inputGot <- inp
				})
			},
		})
	}()

	cliPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer cliPC.Close()

	cl, err := Dial(ctx, cliPC, srvPC.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	st, err := cl.OpenDesktopStream(ctx, DesktopConfig{
		Width:   1920,
		Height:  1080,
		Scale:   2.0,
		MaxFPS:  60,
		Codecs:  []string{"jpeg"},
		Program: true,
	})
	if err != nil {
		t.Fatalf("OpenDesktopStream: %v", err)
	}
	defer st.Close()

	kind, _, frame, _, _, err := ReadDesktopMsg(st)
	if err != nil || kind != DesktopMsgFrame || frame == nil || frame.Seq != 1 || string(frame.Data) == "" {
		t.Fatalf("ReadDesktopMsg frame = kind=%d frame=%+v err=%v", kind, frame, err)
	}
	if err := WriteDesktopJSON(st, DesktopMsgAck, DesktopAck{Seq: frame.Seq}); err != nil {
		t.Fatalf("WriteDesktopAck: %v", err)
	}
	if err := WriteDesktopJSON(st, DesktopMsgInput, DesktopInput{Kind: "move", X: 320, Y: 240}); err != nil {
		t.Fatalf("WriteDesktopInput: %v", err)
	}
	if err := WriteDesktopJSON(st, DesktopMsgInput, DesktopInput{Kind: "button", X: 320, Y: 240, Button: 0, Down: true}); err != nil {
		t.Fatalf("WriteDesktopInput down: %v", err)
	}
	if err := WriteDesktopJSON(st, DesktopMsgInput, DesktopInput{Kind: "button", X: 320, Y: 240, Button: 0, Down: false}); err != nil {
		t.Fatalf("WriteDesktopInput up: %v", err)
	}
	want := []DesktopInput{
		{Kind: "move", X: 320, Y: 240},
		{Kind: "button", X: 320, Y: 240, Button: 0, Down: true},
		{Kind: "button", X: 320, Y: 240, Button: 0, Down: false},
	}
	for i, w := range want {
		select {
		case inp := <-inputGot:
			if inp.Kind != w.Kind || inp.X != w.X || inp.Y != w.Y || inp.Button != w.Button || inp.Down != w.Down || !inp.Program {
				t.Fatalf("input %d = %+v, want %+v", i, inp, w)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for desktop input %d (%s)", i, w.Kind)
		}
	}
}

func TestIsTailscaleAddr(t *testing.T) {
	if !isTailscaleAddr(netip.MustParseAddr("100.94.4.124")) {
		t.Fatal("expected 100.94.4.124 to be Tailscale CGNAT")
	}
	if isTailscaleAddr(netip.MustParseAddr("192.168.1.10")) {
		t.Fatal("did not expect 192.168.1.10 to be Tailscale")
	}
	_ = io.Discard
}
