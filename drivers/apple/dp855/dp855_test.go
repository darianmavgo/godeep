package dp855

import (
	"context"
	"encoding/binary"
	"image"
	"strings"
	"sync"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/proc"
)

type fakeDisplayBus struct {
	mu   sync.Mutex
	regs map[byte]byte
	edid []byte
}

func (f *fakeDisplayBus) ReadRaw(_ context.Context, addr, reg byte, n int) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if addr == EDIDAddr {
		return append([]byte(nil), f.edid[int(reg):int(reg)+n]...), nil
	}
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = f.regs[reg+byte(i)]
	}
	return out, nil
}

func (f *fakeDisplayBus) Write(_ context.Context, _ byte, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	reg := data[0]
	for i := 1; i < len(data); i++ {
		f.regs[reg+byte(i-1)] = data[i]
	}
	return nil
}

func makeEDID(w, h int) []byte {
	b := make([]byte, 128)
	copy(b[0:8], []byte{0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x00})
	// DTD at offset 54: pixel clock != 0, hActive, vActive.
	binary.LittleEndian.PutUint16(b[54:], 14850) // 148.5 MHz
	b[56] = byte(w & 0xff)
	b[58] = byte((w >> 8 & 0xf) << 4)
	b[59] = byte(h & 0xff)
	b[61] = byte((h >> 8 & 0xf) << 4)
	var sum byte
	for i := 0; i < 127; i++ {
		sum += b[i]
	}
	b[127] = -sum
	return b
}

func TestDP855AndEDID(t *testing.T) {
	bus := &fakeDisplayBus{
		regs: map[byte]byte{
			regChipIDLo:  0x55,
			regChipIDHi:  0x08,
			regHPDStatus: 0x01,
			regLinkRate:  0x14,
			regLaneCount: 4,
		},
		edid: makeEDID(3840, 2160),
	}
	for _, d := range Drivers() {
		dev.Register(d)
	}
	dev.Register(dev.Driver{Compatible: "test,dp-i2c", Run: func(ctx context.Context, d *dev.Device) error {
		d.Ready(bus)
		<-ctx.Done()
		return nil
	}})

	mgr := dev.NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx, []dev.Node{
		{Name: "i2c2", Compatible: "test,dp-i2c"},
		{Name: "hdmi0", Compatible: Compatible, Needs: []string{"i2c2"}, Config: Config{Bus: "i2c2", Addr: 0x10}},
	})
	svc, err := mgr.Get(ctx, "hdmi0")
	if err != nil {
		t.Fatal(err)
	}
	br := svc.(*Bridge)
	if got := br.PreferredMode(); got != image.Pt(3840, 2160) {
		t.Fatalf("PreferredMode = %v, want 3840x2160", got)
	}
	if err := br.SetOutput(ctx, true); err != nil {
		t.Fatal(err)
	}
	if d := br.Devices()[0]; !strings.Contains(d, "0x0855") || !strings.Contains(d, "3840x2160") {
		t.Fatalf("Devices = %q", d)
	}
}
