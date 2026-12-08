package kernel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/netdev"
	"godeep/kernel/proc"
	"godeep/net/netstack"
)

// nicWait is how long netd waits for a network device to appear; raWait
// how long it waits for an IPv6 router advertisement before handing out
// the stack with only its link-local address.
const (
	nicWait = 10 * time.Second
	raWait  = 8 * time.Second
)

// startNet starts "netd": it waits for the first device whose service is a
// netdev.NIC, runs the TCP/IP stack on it, configures it (cfg if it has an
// address; else router advertisements), and resolves the
// returned PendingNet with it (or with the error saying why there is none).
// IPv6 only: link-local at once, SLAAC from router advertisements.
func startNet(ctx context.Context, tab *proc.Table, mgr *dev.Manager, cfg netstack.Config, wait time.Duration, log io.Writer) *cap.PendingNet {
	switch {
	case wait == 0:
		wait = nicWait
	case wait < 0:
		wait = 100 * 365 * 24 * time.Hour
	}
	pn := cap.NewPendingNet()
	tab.Spawn(ctx, 0, proc.Spec{Name: "netd", Stdout: log, Main: func(ctx context.Context, p *proc.Proc) error {
		name, nic, err := findNIC(ctx, mgr, wait)
		if err != nil {
			pn.Resolve(nil, err)
			return nil
		}
		st, err := netstack.New(&followNIC{mgr: mgr, name: name, cur: nic}, cfg)
		if err != nil {
			pn.Resolve(nil, err)
			return err
		}
		defer st.Close()
		p.Go(func(ctx context.Context) {
			if err := st.RunRX(ctx); err != nil {
				fmt.Fprintf(log, "netd: receive stopped: %v\n", err)
			}
		})
		p.Go(func(ctx context.Context) { st.RunTX(ctx) })
		if !cfg.Addr.IsValid() {
			if f, ok := nic.(netdev.Fallback); ok {
				// A NIC with its own well-known address (the USB-C
				// gadget): add it beside the MAC's link-local one.
				if err := st.Configure(netstack.Config{Addr: f.FallbackAddr()}, "fixed link-local"); err != nil {
					fmt.Fprintf(log, "netd: %v\n", err)
				}
			}
			// IPv6 only: no DHCP. The link-local address works at once;
			// a router advertisement adds a routable address, the default
			// route and name servers whenever one arrives.
			rctx, cancel := context.WithTimeout(ctx, raWait)
			err := st.WaitRouted(rctx)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					pn.Resolve(nil, ctx.Err())
					return nil
				}
				fmt.Fprintf(log, "netd: no IPv6 router advertisement in %v; link-local only until one comes\n", raWait)
			}
		}
		pn.Resolve(st, nil)
		fmt.Fprintf(log, "netd: %s up, %s\n", name, st.Devices()[0])
		<-ctx.Done()
		return nil
	}})
	return pn
}

// findNIC polls the device manager until a ready device publishes a NIC
// with a link (netdev.Link: Wi-Fi that has joined, a USB gadget the other
// computer has configured; a NIC without LinkUp always counts).
func findNIC(ctx context.Context, mgr *dev.Manager, wait time.Duration) (string, netdev.NIC, error) {
	deadline := time.Now().Add(wait)
	for {
		for _, s := range mgr.List() {
			if nic, ok := s.Service.(netdev.NIC); ok && s.State == dev.Ready {
				if l, ok := nic.(netdev.Link); ok && !l.LinkUp() {
					continue
				}
				return s.Name, nic, nil
			}
		}
		if time.Now().After(deadline) {
			return "", nil, fmt.Errorf("%w: no network device", cap.ErrNoNetwork)
		}
		t := time.NewTimer(50 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return "", nil, ctx.Err()
		}
	}
}

// followNIC is the NIC the stack sees: when the driver behind it restarts
// (its NIC returns netdev.ErrDown), it waits for the device to be ready
// again and carries on with the new instance, so open connections survive
// a driver restart.
type followNIC struct {
	mgr  *dev.Manager
	name string

	mu  sync.Mutex
	cur netdev.NIC
}

func (f *followNIC) nic() netdev.NIC { f.mu.Lock(); defer f.mu.Unlock(); return f.cur }
func (f *followNIC) MAC() [6]byte    { return f.nic().MAC() }
func (f *followNIC) MTU() int        { return f.nic().MTU() }

func (f *followNIC) Send(ctx context.Context, frame []byte) error {
	for {
		n := f.nic()
		err := n.Send(ctx, frame)
		if !errors.Is(err, netdev.ErrDown) {
			return err
		}
		if err := f.rebind(ctx, n); err != nil {
			return err
		}
	}
}

func (f *followNIC) Recv(ctx context.Context) ([]byte, error) {
	for {
		n := f.nic()
		frame, err := n.Recv(ctx)
		if !errors.Is(err, netdev.ErrDown) {
			return frame, err
		}
		if err := f.rebind(ctx, n); err != nil {
			return nil, err
		}
	}
}

// rebind waits for a NIC other than old: the restarted driver's under the
// same name, or, when that device is gone (an unplugged USB adapter), the
// next NIC that shows up under any name.
func (f *followNIC) rebind(ctx context.Context, old netdev.NIC) error {
	for {
		if f.nic() != old {
			return nil // the other pump already rebound
		}
		var next netdev.NIC
		f.mu.Lock()
		want := f.name
		f.mu.Unlock()
		name := want
		for _, s := range f.mgr.List() {
			n, ok := s.Service.(netdev.NIC)
			if !ok || s.State != dev.Ready || n == old {
				continue
			}
			if s.Name == want { // the same device back: preferred
				next, name = n, s.Name
				break
			}
			if next == nil {
				next, name = n, s.Name
			}
		}
		if next != nil {
			f.mu.Lock()
			if f.cur == old {
				f.cur, f.name = next, name
			}
			f.mu.Unlock()
			return nil
		}
		t := time.NewTimer(20 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
}
