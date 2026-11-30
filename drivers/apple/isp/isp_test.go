package isp

import (
	"context"
	"strings"
	"testing"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/asc/asctest"
	"godeep/kernel/dma"
	"godeep/kernel/rtkit"
)

func TestISPStreamAndCapture(t *testing.T) {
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
		switch uint32(m.Data >> 48) {
		case CmdStartStream, CmdStopStream:
			return []rtkit.Message{{EP: Endpoint, Data: uint64(EvtCmdAck) << 48}}
		case CmdPostBuffer:
			return []rtkit.Message{{EP: Endpoint, Data: uint64(EvtFrameDone)<<48 | 1<<24 | 65536}}
		}
		return nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mem := make([]byte, 1<<18)
	alloc := dma.New(dma.Region{Base: 0x1000_0000, Mem: mem})

	mb := asc.New(model.F)
	go mb.Run(ctx, nil)
	rk := rtkit.New("isp", mb, alloc, nil)
	go rk.Run(ctx)

	cam, err := Start(ctx, rk, alloc)
	if err != nil {
		t.Fatal(err)
	}
	if err := cam.StartStream(ctx, 1920, 1080, 30); err != nil {
		t.Fatal(err)
	}
	buf, err := alloc.Alloc(65536, 16384)
	if err != nil {
		t.Fatal(err)
	}
	defer buf.Free()

	fr, err := cam.CaptureFrame(ctx, buf)
	if err != nil || fr.Width != 1920 || fr.Height != 1080 || fr.Seq != 1 || fr.Bytes != 65536 {
		t.Fatalf("CaptureFrame = %+v, %v", fr, err)
	}
	if d := cam.Devices()[0]; !strings.Contains(d, "1920x1080@30fps") || !strings.Contains(d, "1 frames") {
		t.Fatalf("Devices = %q", d)
	}
	if err := cam.StopStream(ctx); err != nil {
		t.Fatal(err)
	}
}
