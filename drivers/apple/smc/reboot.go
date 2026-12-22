package smc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/fdt"
)

// RebootCompatible is the device-tree compatible string for the SMC reboot child.
const RebootCompatible = "apple,smc-reboot"

// Boot stage values written to the PMU's boot_stage NVMEM cell
// (Asahi Linux drivers/power/reset/macsmc-reboot.c).
const (
	BootStageShutdown      byte = 0x00 // clean shutdown / reboot
	BootStageIBootDone     byte = 0x2f // last stage of iBoot
	BootStageKernelStarted byte = 0x30 // OS kernel started
)

// SMC 'MBSE' key action codes (Asahi Linux macsmc-reboot.c).
const (
	MBSEKey         = "MBSE"
	MBSERestartWarn = "rest" // restart warning (reboot notifier)
	MBSERestart     = "phra" // PE Halt Restart Action (triggers clean restart)
	MBSEPowerOffW   = "offw" // shutdown warning
	MBSEPowerOff    = "off1" // shutdown
)

// SPMIBus is the SPMI controller interface needed to read and write PMU NVMEM cells.
type SPMIBus interface {
	Read(sid byte, addr uint16, n int) ([]byte, error)
	Write(sid byte, addr uint16, data []byte) error
}

// NVMEMCell describes one 1-byte (or sub-byte bitfield) PMU NVMEM cell on an SPMI PMIC.
type NVMEMCell struct {
	SPMI      string // SPMI bus device name (e.g. "spmi@2920a1300")
	SID       byte   // PMIC slave ID on the SPMI bus (e.g. 0xf)
	Addr      uint16 // 16-bit PMIC register address
	BitOffset uint8  // bit offset within the byte (DT "bits" cell 0; 0 if absent)
	BitLen    uint8  // bit width (DT "bits" cell 1; 8 if absent)
	Present   bool
}

// FullByte reports whether the cell occupies the entire register byte.
func (c NVMEMCell) FullByte() bool {
	return c.BitOffset == 0 && (c.BitLen == 0 || c.BitLen >= 8)
}

// Extract returns the cell's value from raw register byte.
func (c NVMEMCell) Extract(raw byte) byte {
	if c.FullByte() {
		return raw
	}
	mask := byte((1 << c.BitLen) - 1)
	return (raw >> c.BitOffset) & mask
}

// Insert updates the cell's bits in cur and returns the new register byte.
func (c NVMEMCell) Insert(cur, val byte) byte {
	if c.FullByte() {
		return val
	}
	mask := byte(((1 << c.BitLen) - 1) << c.BitOffset)
	return (cur &^ mask) | ((val << c.BitOffset) & mask)
}

// RebootConfig holds the PMU NVMEM cells referenced by the SMC's reboot child node.
type RebootConfig struct {
	SPMI           string // SPMI bus device name
	ShutdownFlag   NVMEMCell
	BootStage      NVMEMCell
	BootErrorCount NVMEMCell
	PanicCount     NVMEMCell
	PMSetting      NVMEMCell
}

// RebootConfigFromFDT resolves the SMC reboot child node's nvmem-cells on the
// SPMI PMIC (matching Asahi Linux macsmc-reboot.c and t6000/j316s DT).
func RebootConfigFromFDT(smcNode *fdt.Node) (RebootConfig, error) {
	var cfg RebootConfig
	if smcNode == nil {
		return cfg, errors.New("smc-reboot: nil SMC node")
	}
	var rb *fdt.Node
	for _, ch := range smcNode.Children {
		if ch.Compatible(RebootCompatible) || ch.Name == "reboot" {
			rb = ch
			break
		}
	}
	if rb == nil {
		return cfg, errors.New("smc-reboot: no reboot child under SMC")
	}
	cells := rb.U32s("nvmem-cells")
	names := rb.Strings("nvmem-cell-names")
	if len(cells) == 0 || len(names) == 0 {
		return cfg, errors.New("smc-reboot: no nvmem-cells on reboot node")
	}
	found := 0
	for i := 0; i < len(cells) && i < len(names); i++ {
		cellNode := rb.ByPhandle(cells[i])
		if cellNode == nil {
			continue
		}
		reg := cellNode.U32s("reg")
		if len(reg) < 2 {
			continue
		}
		var pmic *fdt.Node
		for p := cellNode.Parent; p != nil; p = p.Parent {
			if p.Parent != nil && (p.Parent.Compatible("apple,t6000-spmi") ||
				p.Parent.Compatible("apple,t8103-spmi") ||
				p.Parent.Compatible("apple,spmi")) {
				pmic = p
				break
			}
		}
		if pmic == nil || len(pmic.U32s("reg")) == 0 {
			continue
		}
		c := NVMEMCell{
			SPMI:      pmic.Parent.Name,
			SID:       byte(pmic.U32s("reg")[0]),
			Addr:      uint16(reg[0]),
			BitOffset: 0,
			BitLen:    8,
			Present:   true,
		}
		if bits := cellNode.U32s("bits"); len(bits) >= 2 {
			c.BitOffset = uint8(bits[0])
			c.BitLen = uint8(bits[1])
		}
		if cfg.SPMI == "" {
			cfg.SPMI = c.SPMI
		}
		switch names[i] {
		case "shutdown_flag":
			cfg.ShutdownFlag = c
			found++
		case "boot_stage":
			cfg.BootStage = c
			found++
		case "boot_error_count":
			cfg.BootErrorCount = c
			found++
		case "panic_count":
			cfg.PanicCount = c
			found++
		case "pm_setting":
			cfg.PMSetting = c
			found++
		}
	}
	if found == 0 || cfg.SPMI == "" {
		return cfg, errors.New("smc-reboot: no usable SPMI NVMEM cells found")
	}
	return cfg, nil
}

type rebootPMU struct {
	bus SPMIBus
	cfg RebootConfig
}

// SetRebootPMU attaches the SPMI PMU NVMEM bus and cell map used during clean
// reboot and power-off.
func (s *SMC) SetRebootPMU(bus SPMIBus, cfg RebootConfig) {
	s.rebootPMU.Store(&rebootPMU{bus: bus, cfg: cfg})
}

func readNVMEMCell(bus SPMIBus, c NVMEMCell) (byte, error) {
	b, err := bus.Read(c.SID, c.Addr, 1)
	if err != nil {
		return 0, err
	}
	if len(b) < 1 {
		return 0, fmt.Errorf("smc: short nvmem read at %#x", c.Addr)
	}
	return c.Extract(b[0]), nil
}

func writeNVMEMCell(bus SPMIBus, c NVMEMCell, val byte) error {
	if c.FullByte() {
		return bus.Write(c.SID, c.Addr, []byte{val})
	}
	b, err := bus.Read(c.SID, c.Addr, 1)
	if err != nil {
		return err
	}
	if len(b) < 1 {
		return fmt.Errorf("smc: short nvmem read at %#x", c.Addr)
	}
	return bus.Write(c.SID, c.Addr, []byte{c.Insert(b[0], val)})
}

// Reboot performs a clean Apple SMC restart (Asahi Linux macsmc-reboot.c):
//   1. Send MBSE = 'rest' (restart warning)
//   2. Clear PMU NVMEM boot_error_count, panic_count, boot_stage (= 0x00), and shutdown_flag (= 0)
//   3. Send MBSE = 'phra' (PE Halt Restart Action — triggers clean hardware reset)
//   4. Wait up to 2 s for reset; returns an error if the machine is still running.
func (s *SMC) Reboot(ctx context.Context) error {
	// Step 1: restart warning (best-effort; still proceed to clear NVMEM & send phra).
	_ = s.WriteU32(ctx, MBSEKey, Key(MBSERestartWarn))

	// Step 2: mark clean reboot in PMU NVMEM so iBoot does not count an unclean reset.
	if p := s.rebootPMU.Load(); p != nil && p.bus != nil {
		if p.cfg.BootErrorCount.Present {
			_ = writeNVMEMCell(p.bus, p.cfg.BootErrorCount, 0)
		}
		if p.cfg.PanicCount.Present {
			_ = writeNVMEMCell(p.bus, p.cfg.PanicCount, 0)
		}
		if p.cfg.BootStage.Present {
			_ = writeNVMEMCell(p.bus, p.cfg.BootStage, BootStageShutdown)
		}
		if p.cfg.ShutdownFlag.Present {
			_ = writeNVMEMCell(p.bus, p.cfg.ShutdownFlag, 0)
		}
	}

	// Step 3: trigger clean restart via SMC.
	if err := s.WriteU32(ctx, MBSEKey, Key(MBSERestart)); err != nil {
		return fmt.Errorf("smc: MBSE=%s: %w", MBSERestart, err)
	}

	// Step 4: wait up to 2 s for the SMC reset to land.
	t := time.NewTimer(2 * time.Second)
	defer t.Stop()
	select {
	case <-t.C:
		return errors.New("smc: still running 2 s after reboot")
	case <-ctx.Done():
		return ctx.Err()
	}
}

type rebootStatus struct {
	prevBootErrors byte
	prevPanics     byte
	bootStageSet   bool
}

func (r *rebootStatus) Devices() []string {
	return []string{fmt.Sprintf("boot_stage=%#x (prev boot_errors=%d panics=%d)",
		BootStageKernelStarted, r.prevBootErrors, r.prevPanics)}
}

// RebootDriver initializes the PMU NVMEM boot/error cells once the SMC and
// SPMI bus are up (setting boot_stage = 0x30, clearing shutdown_flag,
// boot_error_count, and panic_count) and attaches the PMU to the SMC for
// clean reboots.
func RebootDriver() dev.Driver {
	return dev.Driver{Compatible: RebootCompatible, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(RebootConfig)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("smc-reboot: no configuration from the board")
		}
		v, err := d.Lookup(ctx, "smc")
		if err != nil {
			return err
		}
		s, ok := v.(*SMC)
		if !ok {
			return errors.New("smc-reboot: smc is not an SMC")
		}
		v, err = d.Lookup(ctx, c.SPMI)
		if err != nil {
			return err
		}
		bus, ok := v.(SPMIBus)
		if !ok {
			return fmt.Errorf("smc-reboot: %s is not an SPMI bus", c.SPMI)
		}

		st := &rebootStatus{}
		if c.BootStage.Present {
			if err := writeNVMEMCell(bus, c.BootStage, BootStageKernelStarted); err != nil {
				d.Logf("smc-reboot: failed to set boot_stage=%#x: %v", BootStageKernelStarted, err)
			} else {
				st.bootStageSet = true
			}
		}
		if c.ShutdownFlag.Present {
			if err := writeNVMEMCell(bus, c.ShutdownFlag, 0); err != nil {
				d.Logf("smc-reboot: failed to clear shutdown_flag: %v", err)
			}
		}
		if c.BootErrorCount.Present {
			if n, err := readNVMEMCell(bus, c.BootErrorCount); err != nil {
				d.Logf("smc-reboot: failed to read boot_error_count: %v", err)
			} else {
				st.prevBootErrors = n
			}
		}
		if c.PanicCount.Present {
			if n, err := readNVMEMCell(bus, c.PanicCount); err != nil {
				d.Logf("smc-reboot: failed to read panic_count: %v", err)
			} else {
				st.prevPanics = n
			}
		}
		if st.prevBootErrors != 0 || st.prevPanics != 0 {
			d.Logf("smc-reboot: PMU logged %d boot error(s) and %d panic(s); clearing",
				st.prevBootErrors, st.prevPanics)
		}
		if c.PanicCount.Present && st.prevPanics != 0 {
			if err := writeNVMEMCell(bus, c.PanicCount, 0); err != nil {
				d.Logf("smc-reboot: failed to clear panic_count: %v", err)
			}
		}
		if c.BootErrorCount.Present && st.prevBootErrors != 0 {
			if err := writeNVMEMCell(bus, c.BootErrorCount, 0); err != nil {
				d.Logf("smc-reboot: failed to clear boot_error_count: %v", err)
			}
		}

		s.SetRebootPMU(bus, c)
		d.Ready(st)
		<-ctx.Done()
		return nil
	}}
}
