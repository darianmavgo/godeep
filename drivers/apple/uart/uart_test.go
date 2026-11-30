package uart

import (
	"context"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/irq"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
)

type fakeUART struct {
	mu      sync.Mutex
	f       *mmio.Fake
	rx      []byte
	tx      []byte
	fifo    bool
	txFull  bool
	w1cSeen uint32
}

func newFakeUART(fifo bool) *fakeUART {
	u := &fakeUART{f: mmio.NewFake(), fifo: fifo}
	if fifo {
		u.f.Set(UFCON, UFCON_FIFO_EN)
	}
	u.f.OnRead = func(f *mmio.Fake, off uint64) (uint32, bool) {
		u.mu.Lock()
		defer u.mu.Unlock()
		switch off {
		case UTRSTAT:
			var v uint32
			if len(u.rx) > 0 {
				v |= UTRSTAT_RX_READY
			}
			if !u.txFull {
				v |= UTRSTAT_TX_BUF_EMPTY | UTRSTAT_TX_EMPTY
			}
			return v, true
		case UFSTAT:
			var v uint32
			if u.fifo {
				if len(u.rx) >= 16 {
					v |= UFSTAT_RX_FULL
				} else {
					v |= uint32(len(u.rx)) & UFSTAT_RX_CNT_MASK
				}
				if u.txFull {
					v |= UFSTAT_TX_FULL
				}
			}
			return v, true
		case URXH:
			if len(u.rx) == 0 {
				return 0, true
			}
			b := u.rx[0]
			u.rx = u.rx[1:]
			return uint32(b), true
		}
		return 0, false
	}
	u.f.OnWrite = func(f *mmio.Fake, off uint64, val uint32) bool {
		u.mu.Lock()
		defer u.mu.Unlock()
		switch off {
		case UTXH:
			u.tx = append(u.tx, byte(val))
			return true
		case UTRSTAT:
			u.w1cSeen |= val
			return true
		}
		return false
	}
	return u
}

func (u *fakeUART) pushRX(s string) {
	u.mu.Lock()
	u.rx = append(u.rx, s...)
	u.mu.Unlock()
}

func (u *fakeUART) getTX() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return string(u.tx)
}

func TestPolledTXRX(t *testing.T) {
	for _, fifo := range []bool{false, true} {
		name := "nofifo"
		if fifo {
			name = "fifo"
		}
		t.Run(name, func(t *testing.T) {
			u := newFakeUART(fifo)
			dev.Register(Driver(func(uint64) mmio.Regs { return u.f }))
			in := make(chan byte, 4)
			m := dev.NewManager(proc.NewTable(), nil, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m.Start(ctx, []dev.Node{{
				Name:       "serial0",
				Compatible: Compatible,
				Reg:        []dev.Range{{Base: 0x39b200000, Size: 0x4000}},
				Config:     Config{In: in},
			}})
			svc, err := m.Get(ctx, "serial0")
			if err != nil {
				t.Fatal(err)
			}
			if ucon := u.f.Get(UCON); ucon&(UCON_RX_IRQ_POLL|UCON_TX_IRQ_POLL) != UCON_RX_IRQ_POLL|UCON_TX_IRQ_POLL {
				t.Fatalf("UCON = %#x, want RX and TX enabled", ucon)
			}

			s := svc.(*Service)
			if n, err := s.Write([]byte("hello\n")); err != nil || n != 6 {
				t.Fatalf("Write = %d, %v", n, err)
			}
			if got := u.getTX(); got != "hello\n" {
				t.Fatalf("TX = %q", got)
			}

			u.pushRX("help!")
			deadline := time.Now().Add(5 * time.Second)
			for !strings.Contains(s.Devices()[0], "rx 4 bytes (1 dropped)") {
				if time.Now().After(deadline) {
					t.Fatalf("Devices = %v", s.Devices())
				}
				time.Sleep(time.Millisecond)
			}
			if got := string([]byte{<-in, <-in, <-in, <-in}); got != "help" {
				t.Fatalf("RX = %q", got)
			}
		})
	}
}

type fakeIRQController struct {
	mu      sync.Mutex
	enabled map[int]bool
}

func (c *fakeIRQController) Enable(id int)  { c.mu.Lock(); c.enabled[id] = true; c.mu.Unlock() }
func (c *fakeIRQController) Disable(id int) { c.mu.Lock(); c.enabled[id] = false; c.mu.Unlock() }

func TestIRQAndConn(t *testing.T) {
	u := newFakeUART(true)
	ctl := &fakeIRQController{enabled: map[int]bool{}}
	bridge := irq.NewBridge(ctl)

	dev.Register(Driver(func(uint64) mmio.Regs { return u.f }))
	m := dev.NewManager(proc.NewTable(), bridge, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx, []dev.Node{{
		Name:       "serial0",
		Compatible: Compatible,
		Reg:        []dev.Range{{Base: 0x39b200000, Size: 0x4000}},
		Config:     Config{IRQ: 42},
	}})
	svc, err := m.Get(ctx, "serial0")
	if err != nil {
		t.Fatal(err)
	}
	s := svc.(*Service)
	conn := s.Conn(ctx)
	defer conn.Close()

	// Verify read deadline works when idle.
	conn.SetReadDeadline(time.Now().Add(10 * time.Millisecond))
	buf := make([]byte, 16)
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("expected timeout error")
	} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Fatalf("want net.Error timeout, got %v", err)
	}
	conn.SetReadDeadline(time.Time{})

	// Deliver RX via IRQ.
	want := "SSH-2.0\r\n"
	u.pushRX(want)
	bridge.Dispatch(42)

	gotBuf := make([]byte, len(want))
	if _, err := io.ReadFull(conn, gotBuf); err != nil {
		t.Fatal(err)
	}
	if string(gotBuf) != want {
		t.Fatalf("Read = %q", gotBuf)
	}
	if _, err := conn.Write([]byte("OK")); err != nil {
		t.Fatal(err)
	}
	if got := u.getTX(); got != "OK" {
		t.Fatalf("TX = %q", got)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		u.mu.Lock()
		w1c := u.w1cSeen
		u.mu.Unlock()
		if w1c == UTRSTAT_RX_THRESH|UTRSTAT_RX_TIMEOUT {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("W1C ack = %#x", w1c)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestConfigFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("serial@39b200000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39b200000, Size: 0x4000})
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(blob)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ConfigFromFDT(root.Find("/serial@39b200000"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Power) != 0 {
		t.Fatalf("Power = %v", cfg.Power)
	}
}
