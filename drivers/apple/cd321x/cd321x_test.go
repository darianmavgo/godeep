package cd321x

import (
	"context"
	"encoding/binary"
	"strings"
	"sync"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/proc"
)

type fakePDBus struct {
	mu      sync.Mutex
	regs    map[byte][]byte
	lastCmd string
}

func (b *fakePDBus) ReadReg(_ context.Context, _ byte, reg byte, n int) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v := b.regs[reg]
	if len(v) > n {
		v = v[:n]
	}
	return append([]byte(nil), v...), nil
}

func (b *fakePDBus) Write(_ context.Context, _ byte, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	reg := data[0]
	payload := append([]byte(nil), data[2:]...)
	if reg == RegCmd1 {
		cmd := string(payload)
		b.lastCmd = cmd
		if cmd == "BAD!" {
			b.regs[RegCmd1] = []byte("!CMD")
		} else {
			b.regs[RegCmd1] = []byte{0, 0, 0, 0}
			if cmd == CmdSwapDataRole {
				cur := binary.LittleEndian.Uint32(b.regs[RegStatus])
				cur ^= StatusDataRoleDFP
				var buf [4]byte
				binary.LittleEndian.PutUint32(buf[:], cur)
				b.regs[RegStatus] = buf[:]
			}
		}
		return nil
	}
	b.regs[reg] = payload
	return nil
}

func TestCD321x(t *testing.T) {
	// 20V (400 * 50mV) / 5.0A (500 * 10mA) USB-PD Fixed PDO.
	var pdo [4]byte
	binary.LittleEndian.PutUint32(pdo[:], uint32(400)<<10|uint32(500))
	var st [4]byte
	binary.LittleEndian.PutUint32(st[:], StatusPlugPresent|StatusDataRoleDFP)
	var ver [4]byte
	binary.LittleEndian.PutUint32(ver[:], 0x0402_0001)

	bus := &fakePDBus{regs: map[byte][]byte{
		RegMode:              []byte("APP "),
		RegVersion:           ver[:],
		RegStatus:            st[:],
		RegActiveContractPDO: pdo[:],
	}}
	for _, d := range Drivers() {
		dev.Register(d)
	}
	dev.Register(dev.Driver{Compatible: "test,pd-i2c", Run: func(ctx context.Context, d *dev.Device) error {
		d.Ready(bus)
		<-ctx.Done()
		return nil
	}})

	m := dev.NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx, []dev.Node{
		{Name: "i2c0", Compatible: "test,pd-i2c"},
		{Name: "usb-pd@38", Compatible: Compatible, Needs: []string{"i2c0"}, Config: Config{Bus: "i2c0", Addr: 0x38}},
	})
	svc, err := m.Get(ctx, "usb-pd@38")
	if err != nil {
		t.Fatal(err)
	}
	ctl := svc.(*Controller)

	if mode, err := ctl.Mode(ctx); err != nil || mode != "APP " {
		t.Fatalf("Mode = %q, %v", mode, err)
	}
	if v, err := ctl.Version(ctx); err != nil || v != 0x0402_0001 {
		t.Fatalf("Version = %#x, %v", v, err)
	}
	con, err := ctl.ActiveContract(ctx)
	if err != nil || con.VoltageMV != 20000 || con.CurrentMA != 5000 {
		t.Fatalf("Contract = %+v, %v", con, err)
	}
	if d := ctl.Devices()[0]; !strings.Contains(d, "DFP/sink") || !strings.Contains(d, "PD 20.0V/5.00A") {
		t.Fatalf("Devices = %q", d)
	}

	if err := ctl.SwapDataRole(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := ctl.Status(ctx)
	if err != nil || s.DataDFP {
		t.Fatalf("after SwapDataRole Status = %+v, %v", s, err)
	}
	if _, err := ctl.Exec4CC(ctx, "BAD!", nil, 0); err == nil || !strings.Contains(err.Error(), "!CMD") {
		t.Fatalf("expected !CMD error, got %v", err)
	}
}
