package tmp103

import (
	"context"
	"strings"
	"sync"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/proc"
)

type fakeBus struct {
	mu   sync.Mutex
	regs map[byte]byte
}

func (b *fakeBus) ReadRaw(_ context.Context, _ byte, reg byte, n int) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = b.regs[reg+byte(i)]
	}
	return out, nil
}

func (b *fakeBus) Write(_ context.Context, _ byte, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	reg := data[0]
	for i := 1; i < len(data); i++ {
		b.regs[reg+byte(i-1)] = data[i]
	}
	return nil
}

func TestTMP103(t *testing.T) {
	neg5, neg12 := int8(-5), int8(-12)
	bus := &fakeBus{regs: map[byte]byte{
		RegTemp:  37,
		RegConf:  ConfShutdown,
		RegTLow:  byte(neg5),
		RegTHigh: 85,
	}}
	for _, d := range Drivers() {
		dev.Register(d)
	}
	dev.Register(dev.Driver{Compatible: "test,i2c", Run: func(ctx context.Context, d *dev.Device) error {
		d.Ready(bus)
		<-ctx.Done()
		return nil
	}})

	m := dev.NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx, []dev.Node{
		{Name: "i2c0", Compatible: "test,i2c"},
		{Name: "tmp103@70", Compatible: Compatible, Needs: []string{"i2c0"}, Config: Config{Bus: "i2c0", Addr: 0x70}},
	})
	svc, err := m.Get(ctx, "tmp103@70")
	if err != nil {
		t.Fatal(err)
	}
	s := svc.(*Sensor)

	// Driver should have switched ConfShutdown -> ConfContinuous.
	bus.mu.Lock()
	conf := bus.regs[RegConf]
	bus.mu.Unlock()
	if conf&ConfModeMask != ConfContinuous {
		t.Fatalf("conf = %#x, want continuous", conf)
	}

	temp, err := s.TempC(ctx)
	if err != nil || temp != 37 {
		t.Fatalf("TempC = %d, %v", temp, err)
	}
	low, high, err := s.Limits(ctx)
	if err != nil || low != -5 || high != 85 {
		t.Fatalf("Limits = %d..%d, %v", low, high, err)
	}
	if err := s.SetLimits(ctx, 10, 75); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLimits(ctx, 80, 70); err == nil {
		t.Fatal("expected error for low > high")
	}

	// Negative temperature decoding.
	bus.mu.Lock()
	bus.regs[RegTemp] = byte(neg12)
	bus.mu.Unlock()
	temp, err = s.TempC(ctx)
	if err != nil || temp != -12 {
		t.Fatalf("negative TempC = %d, %v", temp, err)
	}
	if got := s.Devices()[0]; !strings.Contains(got, "-12°C") || !strings.Contains(got, "10..75°C") {
		t.Fatalf("Devices = %q", got)
	}
}
