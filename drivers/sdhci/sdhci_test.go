package sdhci

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
)

// put sets CSD/CID bits [hi:lo] in a long response (bits 127:8 shifted down by 8).
func put(v *[4]uint32, hi, lo int, x uint64) {
	for b := lo; b <= hi; b++ {
		i := b - 8
		if x>>(b-lo)&1 != 0 {
			v[i/32] |= 1 << (i % 32)
		}
	}
}

func TestCapacity(t *testing.T) {
	var v2 [4]uint32
	put(&v2, 127, 126, 1)
	put(&v2, 69, 48, 15159) // a 7.4 GB SDHC card
	if got, err := capacity(v2); err != nil || got != 15160*1024 {
		t.Fatalf("SDHC: %d %v", got, err)
	}
	var v1 [4]uint32
	put(&v1, 73, 62, 3965) // C_SIZE
	put(&v1, 49, 47, 7)    // C_SIZE_MULT: x512
	put(&v1, 83, 80, 9)    // READ_BL_LEN: 512
	if got, err := capacity(v1); err != nil || got != 3966*512 {
		t.Fatalf("SDSC: %d %v", got, err)
	}
	var cid [4]uint32
	put(&cid, 103, 64, uint64('Q')<<32|uint64('E')<<24|uint64('M')<<16|uint64('U')<<8|'!')
	if got := bits(cid, 103, 64); got != uint64('Q')<<32|uint64('E')<<24|uint64('M')<<16|uint64('U')<<8|'!' {
		t.Fatalf("product name bits %#x", got)
	}
}

type fakePCICfg struct {
	regs map[uint64]uint32
	log  []uint64
}

func (c *fakePCICfg) ConfigRead32(reg uint64) uint32 { return c.regs[reg] }
func (c *fakePCICfg) ConfigWrite32(reg uint64, v uint32) {
	c.regs[reg] = v
	c.log = append(c.log, reg)
}

func TestGL9755Quirks(t *testing.T) {
	c := &fakePCICfg{regs: map[uint64]uint32{
		gl9755WT: 0x1,
		gl9755PE: gl9755PEL0s | gl9755PEL1 | 0x55,
	}}
	initGL9755(c)
	if c.regs[gl9755WT]&gl9755WTEn != 0 {
		t.Fatal("WT lock not restored")
	}
	if c.regs[gl9755PE] != 0x55 {
		t.Fatalf("PE = %#x, want 0x55", c.regs[gl9755PE])
	}
}

func TestSDMAReadWrite(t *testing.T) {
	const dmaBase = 0x1000_0000
	dmaMem := make([]byte, 1<<20)
	alloc := dma.New(dma.Region{Base: dmaBase, Mem: dmaMem})
	disk := make([]byte, 16*BlockSize)
	copy(disk[2*BlockSize:], []byte("HELLO_SDMA_CARD!"))

	var mu sync.Mutex
	f := mmio.NewFake()
	f.Set(CAPABILITIES, (50<<8)|capSDMA) // 50 MHz base clock, SDMA capable
	f.Set(HOST_VERSION, 2<<16)           // SDHCI 3.0
	f.Set(PRESENT, presentCard|presentWP)

	var csd, cid [4]uint32
	put(&csd, 127, 126, 1)
	put(&csd, 69, 48, 31) // 16 MB SDHC
	put(&cid, 103, 64, uint64('G')<<32|uint64('L')<<24|uint64('9')<<16|uint64('7')<<8|'5')

	var resp [4]uint32
	var intSt uint32
	f.OnWrite = func(f *mmio.Fake, off uint64, v uint32) bool {
		mu.Lock()
		defer mu.Unlock()
		switch off {
		case CLOCK:
			v &^= resetAll | resetCmdData
			if v&clkIntEnable != 0 {
				v |= clkIntStable
			}
			f.Set(CLOCK, v)
			return true
		case INT_STATUS:
			intSt &^= v
			return true
		case XFER_CMD:
			cmd := int((v >> 24) & 0x3f)
			mode := v & 0xffff
			arg := f.Get(ARGUMENT)
			intSt |= intCmdDone
			switch cmd {
			case 8:
				resp[0] = 0x1aa
			case 41:
				resp[0] = (1 << 31) | (1 << 30) // ready + SDHC
			case 2:
				resp = cid
			case 3:
				resp[0] = 0x1234 << 16
			case 9:
				resp = csd
			case 7:
				intSt |= intXferDone
			case 17, 18, 24, 25:
				n := int(f.Get(BLOCK) >> 16)
				if n == 0 {
					n = 1
				}
				sys := uint64(f.Get(SYS_ADDR))
				if mode&xferDMA == 0 {
					t.Errorf("expected SDMA transfer mode for CMD%d", cmd)
				}
				buf := dmaMem[sys-dmaBase : sys-dmaBase+uint64(n*BlockSize)]
				off := int(arg) * BlockSize
				if cmd == 17 || cmd == 18 {
					copy(buf, disk[off:off+n*BlockSize])
				} else {
					copy(disk[off:off+n*BlockSize], buf)
				}
				intSt |= intXferDone
			}
			return true
		}
		return false
	}
	f.OnRead = func(f *mmio.Fake, off uint64) (uint32, bool) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case off == INT_STATUS:
			return intSt, true
		case off >= RESPONSE && off < RESPONSE+16:
			return resp[(off-RESPONSE)/4], true
		}
		return 0, false
	}

	dev.Register(dev.Driver{Compatible: "test,sdhci-sdma", Run: func(ctx context.Context, d *dev.Device) error {
		return RunWithOptions(ctx, d, f, Options{DMA: alloc, UseDMA: true, GL9755: true})
	}})
	mgr := dev.NewManager(proc.NewTable(), nil, alloc)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx, []dev.Node{{Name: "sd0", Compatible: "test,sdhci-sdma"}})
	svc, err := mgr.Get(ctx, "sd0")
	if err != nil {
		t.Fatal(err)
	}
	card := svc.(*Card)
	if info := card.Devices()[0]; !strings.Contains(info, "SDMA") || !strings.Contains(info, "GL9755") {
		t.Fatalf("Devices = %q", info)
	}

	buf := make([]byte, BlockSize)
	if err := card.ReadBlocks(ctx, 2, buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf, []byte("HELLO_SDMA_CARD!")) {
		t.Fatalf("read = %q", buf[:16])
	}
	wbuf := bytes.Repeat([]byte{0x7e}, 2*BlockSize)
	if err := card.WriteBlocks(ctx, 4, wbuf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(disk[4*BlockSize:6*BlockSize], wbuf) {
		t.Fatal("SDMA write did not land in disk")
	}
}
