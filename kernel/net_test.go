package kernel

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/netdev"
	"godeep/kernel/proc"
	"godeep/net/netstack"
)

// testNIC is a NIC that stops (ErrDown) when its driver instance does.
type testNIC struct {
	gen  int
	rx   chan []byte
	sent chan []byte
	down chan struct{}
}

func (n *testNIC) MAC() [6]byte { return [6]byte{2, 0, 0, 0, 0, byte(n.gen)} }
func (n *testNIC) MTU() int     { return 1500 }
func (n *testNIC) Send(ctx context.Context, f []byte) error {
	select {
	case n.sent <- f:
		return nil
	case <-n.down:
		return netdev.ErrDown
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (n *testNIC) Recv(ctx context.Context) ([]byte, error) {
	select {
	case f := <-n.rx:
		return f, nil
	case <-n.down:
		return nil, netdev.ErrDown
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestFollowNICAcrossRestart(t *testing.T) {
	nics := make(chan *testNIC, 4)
	crash := make(chan struct{}, 1)
	var gen atomic.Int32
	dev.Register(dev.Driver{Compatible: "test,nic", Run: func(ctx context.Context, d *dev.Device) error {
		n := &testNIC{gen: int(gen.Add(1)), rx: make(chan []byte, 1), sent: make(chan []byte, 1), down: make(chan struct{})}
		defer close(n.down)
		d.Ready(n)
		nics <- n
		select {
		case <-ctx.Done():
			return nil
		case <-crash:
			return errors.New("simulated crash") // devmgr restarts the driver
		}
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := dev.NewManager(proc.NewTable(), nil, nil)
	mgr.Start(ctx, []dev.Node{{Name: "net0", Compatible: "test,nic"}})

	name, nic, err := findNIC(ctx, mgr, 5*time.Second)
	if err != nil || name != "net0" {
		t.Fatalf("findNIC: %q %v", name, err)
	}
	first := <-nics
	f := &followNIC{mgr: mgr, name: name, cur: nic}

	first.rx <- []byte("one")
	if got, err := f.Recv(ctx); err != nil || string(got) != "one" {
		t.Fatalf("Recv: %q %v", got, err)
	}

	crash <- struct{}{}
	second := <-nics
	second.rx <- []byte("two")
	if got, err := f.Recv(ctx); err != nil || string(got) != "two" {
		t.Fatalf("Recv after restart: %q %v", got, err)
	}
	if err := f.Send(ctx, []byte("out")); err != nil {
		t.Fatal(err)
	}
	if got := <-second.sent; string(got) != "out" {
		t.Fatalf("sent %q", got)
	}
	if f.MAC()[5] != 2 {
		t.Fatalf("MAC from the old instance: %x", f.MAC())
	}
}

// Cancelling netd during DHCP must resolve PendingNet. Otherwise every
// process waiting on the boot network blocks until its own context ends.
func TestCancelDuringDHCPResolvesPendingNet(t *testing.T) {
	const compat = "test,nic-dhcp"
	got := make(chan *testNIC, 1)
	dev.Register(dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		n := &testNIC{gen: 1, rx: make(chan []byte, 1), sent: make(chan []byte, 8), down: make(chan struct{})}
		defer close(n.down)
		d.Ready(n)
		got <- n
		<-ctx.Done()
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tab := proc.NewTable()
	mgr := dev.NewManager(tab, nil, nil)
	mgr.Start(ctx, []dev.Node{{Name: "net0", Compatible: compat}})
	pn := startNet(ctx, tab, mgr, netstack.Config{}, time.Second, io.Discard)

	var nic *testNIC
	select {
	case nic = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("NIC did not come up")
	}
	select {
	case <-nic.sent:
	case <-time.After(3 * time.Second):
		t.Fatal("DHCP sent nothing")
	}
	cancel()
	wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer wcancel()
	if _, err := pn.Wait(wctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("PendingNet after netd cancel: %v", err)
	}
}

func TestFindNICGivesUp(t *testing.T) {
	mgr := dev.NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx, nil)
	if _, _, err := findNIC(ctx, mgr, 100*time.Millisecond); err == nil {
		t.Fatal("found a NIC on a board without one")
	}
}

// linkNIC is a testNIC with netdev.Link.
type linkNIC struct {
	testNIC
	up atomic.Bool
}

func (n *linkNIC) LinkUp() bool { return n.up.Load() }

// A NIC without a link (Wi-Fi that hasn't joined) is passed over for one
// that has one (a USB-C cable), and picked once its link comes up.
func TestFindNICWaitsForLink(t *testing.T) {
	wifi := &linkNIC{testNIC: testNIC{gen: 1}}
	cable := &linkNIC{testNIC: testNIC{gen: 2}}
	for name, n := range map[string]*linkNIC{"wifi": wifi, "cable": cable} {
		dev.Register(dev.Driver{Compatible: "test,link-" + name, Run: func(ctx context.Context, d *dev.Device) error {
			d.Ready(n)
			<-ctx.Done()
			return nil
		}})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := dev.NewManager(proc.NewTable(), nil, nil)
	mgr.Start(ctx, []dev.Node{{Name: "wlan0", Compatible: "test,link-wifi"}, {Name: "usbgadget", Compatible: "test,link-cable"}})

	if _, _, err := findNIC(ctx, mgr, 200*time.Millisecond); err == nil {
		t.Fatal("findNIC picked a NIC with no link")
	}
	go func() { time.Sleep(100 * time.Millisecond); cable.up.Store(true) }()
	name, nic, err := findNIC(ctx, mgr, 5*time.Second)
	if err != nil || name != "usbgadget" || nic != cable {
		t.Fatalf("findNIC = %q %v, want usbgadget", name, err)
	}
	wifi.up.Store(true)
	cable.up.Store(false)
	if name, _, _ := findNIC(ctx, mgr, 5*time.Second); name != "wlan0" {
		t.Fatalf("findNIC = %q, want wlan0 once it has joined", name)
	}
}
