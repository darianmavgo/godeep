package nvram

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/drivers/apple/spi"
)

// JEDEC SPI NOR flash opcodes (24-bit addressing, covers 0..16 MiB).
const (
	cmdRead   = 0x03 // READ
	cmdPP     = 0x02 // PAGE PROGRAM (up to 256 bytes)
	cmdRDSR   = 0x05 // READ STATUS REGISTER
	cmdWREN   = 0x06 // WRITE ENABLE
	cmdSE4K   = 0x20 // SECTOR ERASE (4 KiB)
	cmdRDID   = 0x9F // READ JEDEC ID
	cmdWake   = 0xAB // RELEASE FROM DEEP POWER-DOWN (iBoot leaves NOR in DPD)
	srWIP     = 0x01 // Write In Progress bit
	norPageSz = 256
)

// NOR is a fenced SPI NOR flash accessor restricted to the NVRAM partition.
// Erase and program operations refuse any address outside [base, base+size).
type NOR struct {
	ctrl spi.Controller
	base uint32 // start offset of the NVRAM partition on the NOR chip (e.g. 0x700000)
	size uint32 // size of the NVRAM partition (e.g. 0x100000)
}

// NewNOR returns a NOR flash accessor fenced to [base, base+size).
func NewNOR(ctrl spi.Controller, base, size uint32) (*NOR, error) {
	if size < PartitionSize || size%DefaultSectorSize != 0 || base%DefaultSectorSize != 0 {
		return nil, fmt.Errorf("nvram/nor: unaligned fence %#x+%#x", base, size)
	}
	return &NOR{ctrl: ctrl, base: base, size: size}, nil
}

// Wake releases the NOR flash from Deep Power-Down (0xAB), which Apple iBoot
// leaves the boot NOR chip in after early boot.
func (n *NOR) Wake(ctx context.Context) error {
	n.ctrl.CS(true)
	err := n.ctrl.Transfer(ctx, []byte{cmdWake}, nil)
	n.ctrl.CS(false)
	if err != nil {
		return err
	}
	time.Sleep(100 * time.Microsecond)
	return nil
}

// ReadJEDECID wakes the NOR flash and reads its 3-byte JEDEC ID (0x9F) using
// half-duplex transfers (matching drivers/apple/spihid).
func (n *NOR) ReadJEDECID(ctx context.Context) ([3]byte, error) {
	if err := n.Wake(ctx); err != nil {
		return [3]byte{}, err
	}
	var id [3]byte
	n.ctrl.CS(true)
	err := n.ctrl.Transfer(ctx, []byte{cmdRDID}, nil)
	if err == nil {
		err = n.ctrl.Transfer(ctx, nil, id[:])
	}
	n.ctrl.CS(false)
	if err != nil {
		return [3]byte{}, err
	}
	if id == ([3]byte{0, 0, 0}) || id == ([3]byte{0xFF, 0xFF, 0xFF}) {
		return id, fmt.Errorf("nvram/nor: invalid JEDEC ID %02x %02x %02x", id[0], id[1], id[2])
	}
	return id, nil
}

// ReadPartition reads the entire fenced NVRAM partition.
func (n *NOR) ReadPartition(ctx context.Context) ([]byte, error) {
	out := make([]byte, n.size)
	for off := uint32(0); off < n.size; off += DefaultSectorSize {
		if err := n.readAt(ctx, n.base+off, out[off:off+DefaultSectorSize]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (n *NOR) readAt(ctx context.Context, addr uint32, dst []byte) error {
	if addr < n.base || uint64(addr)+uint64(len(dst)) > uint64(n.base)+uint64(n.size) {
		return fmt.Errorf("nvram/nor: read %#x+%#x outside fence %#x+%#x", addr, len(dst), n.base, n.size)
	}
	cmd := []byte{cmdRead, byte(addr >> 16), byte(addr >> 8), byte(addr)}
	n.ctrl.CS(true)
	err := n.ctrl.Transfer(ctx, cmd, nil)
	if err == nil {
		err = n.ctrl.Transfer(ctx, nil, dst)
	}
	n.ctrl.CS(false)
	return err
}

func (n *NOR) writeEnable(ctx context.Context) error {
	n.ctrl.CS(true)
	err := n.ctrl.Transfer(ctx, []byte{cmdWREN}, nil)
	n.ctrl.CS(false)
	return err
}

func (n *NOR) waitReady(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	tx := []byte{cmdRDSR, 0}
	rx := make([]byte, 2)
	for {
		n.ctrl.CS(true)
		err := n.ctrl.Transfer(ctx, tx, rx)
		n.ctrl.CS(false)
		if err != nil {
			return err
		}
		if rx[1]&srWIP == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("nvram/nor: timeout waiting for flash ready")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		time.Sleep(time.Millisecond)
	}
}

func (n *NOR) eraseSector(ctx context.Context, addr uint32) error {
	if addr < n.base || addr+DefaultSectorSize > n.base+n.size || addr%DefaultSectorSize != 0 {
		return fmt.Errorf("nvram/nor: erase %#x outside fence %#x+%#x", addr, n.base, n.size)
	}
	if err := n.writeEnable(ctx); err != nil {
		return err
	}
	cmd := []byte{cmdSE4K, byte(addr >> 16), byte(addr >> 8), byte(addr)}
	n.ctrl.CS(true)
	err := n.ctrl.Transfer(ctx, cmd, nil)
	n.ctrl.CS(false)
	if err != nil {
		return err
	}
	return n.waitReady(ctx, 2*time.Second)
}

func (n *NOR) programPage(ctx context.Context, addr uint32, data []byte) error {
	if len(data) == 0 || len(data) > norPageSz {
		return fmt.Errorf("nvram/nor: bad page program size %d", len(data))
	}
	if addr < n.base || uint64(addr)+uint64(len(data)) > uint64(n.base)+uint64(n.size) {
		return fmt.Errorf("nvram/nor: program %#x+%#x outside fence %#x+%#x", addr, len(data), n.base, n.size)
	}
	if err := n.writeEnable(ctx); err != nil {
		return err
	}
	buf := make([]byte, 4+len(data))
	buf[0] = cmdPP
	buf[1] = byte(addr >> 16)
	buf[2] = byte(addr >> 8)
	buf[3] = byte(addr)
	copy(buf[4:], data)
	n.ctrl.CS(true)
	err := n.ctrl.Transfer(ctx, buf, nil)
	n.ctrl.CS(false)
	if err != nil {
		return err
	}
	return n.waitReady(ctx, 500*time.Millisecond)
}

// Apply commits plan to the fenced NVRAM partition, erasing only when
// plan.NeedErase is true and programming only pages that differ from cur.
// It reads back and verifies the committed bank before returning.
func (n *NOR) Apply(ctx context.Context, cur []byte, plan WritePlan) error {
	if uint64(plan.Offset)+uint64(len(plan.Data)) > uint64(n.size) {
		return fmt.Errorf("nvram/nor: plan %#x+%#x exceeds partition %#x", plan.Offset, len(plan.Data), n.size)
	}
	bankAddr := n.base + plan.Offset
	if plan.NeedErase {
		for off := uint32(0); off < uint32(len(plan.Data)); off += DefaultSectorSize {
			if err := n.eraseSector(ctx, bankAddr+off); err != nil {
				return err
			}
		}
	}
	for off := uint32(0); off < uint32(len(plan.Data)); off += norPageSz {
		end := off + norPageSz
		if int(end) > len(plan.Data) {
			end = uint32(len(plan.Data))
		}
		page := plan.Data[off:end]
		if !plan.NeedErase && int(plan.Offset+end) <= len(cur) {
			same := true
			for i, b := range page {
				if cur[plan.Offset+off+uint32(i)] != b {
					same = false
					break
				}
			}
			if same {
				continue
			}
		} else {
			allFF := true
			for _, b := range page {
				if b != 0xFF {
					allFF = false
					break
				}
			}
			if allFF {
				continue
			}
		}
		if err := n.programPage(ctx, bankAddr+off, page); err != nil {
			return err
		}
	}
	// Verify readback of the written bank.
	verify := make([]byte, len(plan.Data))
	for off := uint32(0); off < uint32(len(plan.Data)); off += DefaultSectorSize {
		if err := n.readAt(ctx, bankAddr+off, verify[off:off+DefaultSectorSize]); err != nil {
			return err
		}
	}
	for i, want := range plan.Data {
		if verify[i] != want {
			return fmt.Errorf("nvram/nor: verify mismatch at bank+%#x: got %#02x, want %#02x", i, verify[i], want)
		}
	}
	return nil
}
