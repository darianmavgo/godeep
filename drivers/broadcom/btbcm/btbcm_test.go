package btbcm

import (
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"godeep/drivers/pci"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
)

func TestBluetoothHCIAndACL(t *testing.T) {
	mem := make([]byte, 1<<20)
	alloc := dma.New(dma.Region{Base: 0x1000_0000, Mem: mem})
	bar0 := mmio.NewFake()
	bar2 := mmio.NewFake()
	fn := &pci.Function{Vendor: VendorBroadcom, Device: DeviceBCM4387}

	ctl, err := New(fn, bar0, bar2, alloc)
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()

	// Simulated BCM4387 Bluetooth firmware responding to BAR0 doorbells.
	bar0.OnWrite = func(_ *mmio.Fake, off uint64, v uint32) bool {
		if off != BAR0_DOORBELL {
			return false
		}
		switch uint16(v >> 16) {
		case RingHCICmd:
			for {
				pkt, ok := ctl.cmdRing.pop()
				if !ok {
					break
				}
				op := binary.LittleEndian.Uint16(pkt[0:])
				resp := []byte{HCIEvtCmdComp, 4, 1, byte(op), byte(op >> 8), 0}
				if op == HCIOpReadBDAddr {
					resp[1] = 10
					// LSB-first BD_ADDR -> 11:22:33:44:55:66
					resp = append(resp, 0x66, 0x55, 0x44, 0x33, 0x22, 0x11)
				}
				_ = ctl.evtRing.push(resp)
			}
		case RingACLTX:
			for {
				pkt, ok := ctl.aclTX.pop()
				if !ok {
					break
				}
				_ = ctl.aclRX.push(pkt) // loopback
			}
		}
		return true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ctl.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	addr, err := ctl.ReadBDAddr(ctx)
	if err != nil || addr != [6]byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66} {
		t.Fatalf("ReadBDAddr = %x, %v", addr, err)
	}
	if err := ctl.SetLEScan(ctx, true); err != nil {
		t.Fatal(err)
	}
	want := []byte("L2CAP_PING")
	if err := ctl.SendACL(0x0040, want); err != nil {
		t.Fatal(err)
	}
	h, got, err := ctl.RecvACL(ctx)
	if err != nil || h != 0x0040 || !bytes.Equal(got, want) {
		t.Fatalf("RecvACL = %#x %q %v", h, got, err)
	}
	if d := ctl.Devices()[0]; !strings.Contains(d, "11:22:33:44:55:66") || !strings.Contains(d, "LE scanning") || !strings.Contains(d, "acl tx 1 rx 1") {
		t.Fatalf("Devices = %q", d)
	}
}
