package audio

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/asc/asctest"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/rtkit"
)

type fakeI2C struct {
	mu   sync.Mutex
	regs map[uint16]byte
}

func (f *fakeI2C) ReadRaw(_ context.Context, addr, reg byte, n int) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = f.regs[uint16(addr)<<8|uint16(reg+byte(i))]
	}
	return out, nil
}

func (f *fakeI2C) Write(_ context.Context, addr byte, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	reg := data[0]
	for i := 1; i < len(data); i++ {
		f.regs[uint16(addr)<<8|uint16(reg+byte(i-1))] = data[i]
	}
	return nil
}

func TestTAS2764AndCS42L84(t *testing.T) {
	bus := &fakeI2C{regs: map[uint16]byte{
		0x48<<8 | csRegDevID0:   0x42,
		0x48<<8 | csRegDevID1:   0x84,
		0x48<<8 | csRegJackStat: 0x01,
	}}
	for _, d := range Drivers(nil) {
		dev.Register(d)
	}
	dev.Register(dev.Driver{Compatible: "test,audio-i2c", Run: func(ctx context.Context, d *dev.Device) error {
		d.Ready(bus)
		<-ctx.Done()
		return nil
	}})

	mgr := dev.NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx, []dev.Node{
		{Name: "i2c1", Compatible: "test,audio-i2c"},
		{Name: "amp0", Compatible: CompatTAS2764, Needs: []string{"i2c1"}, Config: I2CConfig{Bus: "i2c1", Addr: 0x38, Slot: 2}},
		{Name: "hp0", Compatible: CompatCS42L84, Needs: []string{"i2c1"}, Config: I2CConfig{Bus: "i2c1", Addr: 0x48}},
	})

	ampSvc, err := mgr.Get(ctx, "amp0")
	if err != nil {
		t.Fatal(err)
	}
	amp := ampSvc.(*TAS2764)
	if err := amp.SetVolume(ctx, 80); err != nil {
		t.Fatal(err)
	}
	if err := amp.SetActive(ctx, true); err != nil {
		t.Fatal(err)
	}
	if d := amp.Devices()[0]; !strings.Contains(d, "active") || !strings.Contains(d, "-20.0 dB") {
		t.Fatalf("TAS2764 Devices = %q", d)
	}

	hpSvc, err := mgr.Get(ctx, "hp0")
	if err != nil {
		t.Fatal(err)
	}
	hp := hpSvc.(*CS42L84)
	if ins, err := hp.JackInserted(ctx); err != nil || !ins {
		t.Fatalf("JackInserted = %v, %v", ins, err)
	}
	if err := hp.SetVolume(ctx, 90); err != nil {
		t.Fatal(err)
	}
	if d := hp.Devices()[0]; !strings.Contains(d, "0x4284") || !strings.Contains(d, "headphones plugged") {
		t.Fatalf("CS42L84 Devices = %q", d)
	}
}

func TestAOPMic(t *testing.T) {
	model := asctest.NewModel(func(m rtkit.Message) []rtkit.Message {
		if m.EP == 0 {
			switch m.Data >> 52 & 0xff {
			case 6:
				return []rtkit.Message{{EP: 0, Data: 1<<52 | 12<<16 | 12}}
			case 2:
				return []rtkit.Message{{EP: 0, Data: 8<<52 | 1<<51 | 1<<32 | 1}}
			case 8:
				return []rtkit.Message{{EP: 0, Data: 7<<52 | rtkit.PwrOn}}
			case 0xb:
				return []rtkit.Message{{EP: 0, Data: m.Data}}
			}
			return nil
		}
		if m.Data&aopMsgSetState != 0 {
			return []rtkit.Message{
				{EP: AOPEndpoint, Data: aopMsgAck},
				{EP: AOPEndpoint, Data: aopMsgCapture | 0x11223344},
			}
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mb := asc.New(model.F)
	go mb.Run(ctx, nil)
	rk := rtkit.New("aop-audio", mb, nil, nil)
	go rk.Run(ctx)

	mic, err := StartAOPMic(ctx, rk)
	if err != nil {
		t.Fatal(err)
	}
	if err := mic.SetCapture(ctx, true, 48000); err != nil {
		t.Fatal(err)
	}
	frame, err := mic.ReadFrame(ctx)
	if err != nil || frame != [4]byte{0x44, 0x33, 0x22, 0x11} {
		t.Fatalf("ReadFrame = %x, %v", frame, err)
	}
	if d := mic.Devices()[0]; !strings.Contains(d, "capturing @ 48000 Hz") || !strings.Contains(d, "1 frames") {
		t.Fatalf("Devices = %q", d)
	}
}
