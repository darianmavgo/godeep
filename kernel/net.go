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

// nicWait is how long netd waits for a network device to appear; dhcpWait
// how long it tries DHCP before falling back to the static setup.
const (
	nicWait   = 10 * time.Second
	dhcpWait  = 8 * time.Second
	dhcpRetry = 30 * time.Second
)

// startNet starts "netd": it waits for the first device whose service is a
// netdev.NIC, runs the TCP/IP stack on it, configures it (cfg if it has an
// address; else DHCP, then fallback if DHCP fails), and resolves the
// returned PendingNet with it (or with the error saying why there is none).
func startNet(ctx context.Context, tab *proc.Table, mgr *dev.Manager, cfg netstack.Config, wait time.Duration, log io.Writer) *cap.PendingNet {
	switch {
	case wait == 0:
		wait = nicWait
	case wait < 0:
		wait = 100 * 365 * 24 * time.Hour
	}
	pn := cap.NewPendingNet()
	st, err := netstack.NewLocal()
	if err != nil {
		pn.Resolve(nil, err)
		return pn
	}
	st.InstallStdNet()
	pn.SetLocal(st.Local())
	tab.Spawn(ctx, 0, proc.Spec{Name: "netd", Stdout: log, Main: func(ctx context.Context, p *proc.Proc) error {
		defer st.Close()
		name, nic, err := findNIC(ctx, mgr, wait)
		if err != nil {
			pn.Resolve(nil, err)
			<-ctx.Done() // this machine has itself yet
			return nil
		}
		link := &followNIC{mgr: mgr, name: name, cur: nic}
		if err := st.Attach(link, cfg); err != nil {
			pn.Resolve(nil, err)
			return err
		}
		p.Go(func(ctx context.Context) {
			if err := st.RunRX(ctx); err != nil {
				fmt.Fprintf(log, "netd: receive stopped: %v\n", err)
			}
		})
		p.Go(func(ctx context.Context) { st.RunTX(ctx) })
		follow := &follower{st: st, log: log, joins: link.joins, was: link.joins()}
		if !cfg.Addr.IsValid() {
			follow.ask(ctx)
			if ctx.Err() != nil {
				// netd is going away before the stack was handed out.
				// Resolve, or every PendingNet waiter blocks forever.
				pn.Resolve(nil, ctx.Err())
				return nil
			}
			if !st.Config().Addr.IsValid() {
				fallback := netstack.LinkLocal(nic.MAC())
				if f, ok := nic.(netdev.Fallback); ok {
					fallback = netstack.Config{Addr: f.FallbackAddr()}
				}
				fmt.Fprintf(log, "netd: no DHCP answer; using link-local %s, DHCP retried every %v\n", fallback.Addr, dhcpRetry)
				if err := st.Configure(fallback, "link-local (DHCP failed)"); err != nil {
					pn.Resolve(nil, err)
					return err
				}
			}
			p.Go(func(ctx context.Context) { follow.run(ctx) })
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

// joins counts how often the NIC has joined a network (0: it can't say).
func (f *followNIC) joins() uint64 {
	if j, ok := f.nic().(netdev.Joiner); ok {
		return j.Joins()
	}
	return 0
}

// follower keeps the stack's address right while it runs: it renews the
// lease at half its time, asks again every dhcpRetry while there is none
// (a cable plugged into a network later), and at once after Wi-Fi joined a
// network or the person went back to automatic.
type follower struct {
	st  *netstack.Stack
	log io.Writer

	joins func() uint64 // followNIC.joins
	was   uint64        // at the last look
	lease netstack.Lease
	next  time.Time // when to ask; zero: never
}

// ask asks for a lease and plans the next time.
func (f *follower) ask(ctx context.Context) {
	if f.st.Manual() {
		f.st.Reassert()
		f.next = time.Time{}
		return
	}
	dctx, cancel := context.WithTimeout(ctx, dhcpWait)
	l, err := f.st.DHCP(dctx)
	cancel()
	now := time.Now()
	switch {
	case err != nil:
		if ctx.Err() == nil {
			fmt.Fprintf(f.log, "netd: DHCP: %v; again in %v\n", err, dhcpRetry)
		}
		f.next = now.Add(dhcpRetry)
	case l.Time <= 0:
		f.lease, f.next = l, time.Time{}
	default:
		if f.lease.Addr.IsValid() && l.Addr != f.lease.Addr {
			fmt.Fprintf(f.log, "netd: DHCP moved us from %s to %s\n", f.lease.Addr, l.Addr)
		}
		f.lease, f.next = l, now.Add(l.Time/2)
	}
}

func (f *follower) run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.st.Changed():
			f.ask(ctx)
			continue
		case <-t.C:
		}
		if n := f.joins(); n != f.was {
			f.was = n
			f.st.NewNetwork()
			f.ask(ctx)
		} else if !f.next.IsZero() && !time.Now().Before(f.next) {
			f.ask(ctx)
		}
	}
}
