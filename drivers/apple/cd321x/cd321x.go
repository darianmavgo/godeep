// Package cd321x drives Apple's CD3217 (TI TPS6598x family) USB-C Power
// Delivery port controllers ("apple,cd321x"), after Linux's
// drivers/usb/typec/tipd/core.c.
//
// Each Thunderbolt/USB-C port on the M1 Pro has a CD3217 on I2C (typically
// addresses 0x38, 0x3a, 0x3b, 0x3f). Registers use TI's length-prefixed I2C
// framing (ReadReg for reads; [reg, len, payload...] over Write for writes).
package cd321x

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"godeep/kernel/dev"
)

// Compatible strings for CD3217 / TPS6598x USB-C PD controllers.
const (
	Compatible     = "apple,cd321x"
	CompatibleTI   = "ti,tps6598x"
	CompatibleUSBC = "usbc,cd3217"
)

// Register addresses (TI TPS6598x / Apple CD3217).
const (
	RegMode              = 0x03 // 4-byte ASCII mode ("APP ", "PTCH", "BOOT")
	RegCmd1              = 0x08 // 4-byte 4CC command register
	RegData1             = 0x09 // command input/output data (up to 64 B)
	RegVersion           = 0x0f // 4-byte firmware version
	RegIntEvent1         = 0x14 // 8-byte interrupt event status
	RegIntClear1         = 0x18 // 8-byte interrupt clear
	RegStatus            = 0x1a // port status (plug, polarity, roles)
	RegPowerState        = 0x20 // 1 byte: system power state, 0 (S0) to 5 (S5)
	RegActiveContractPDO = 0x34 // 4-byte negotiated USB-PD PDO
	RegPowerStatus       = 0x3f // 2-byte power connection & role

	// RegStatus bits.
	StatusPlugPresent = 1 << 0
	StatusUpsideDown  = 1 << 4
	StatusPowerSource = 1 << 5
	StatusDataRoleDFP = 1 << 6

	// 4CC commands (Linux tipd).
	CmdSwapDataRole     = "SWdP" // request USB data role swap
	CmdSwapToSink       = "SWSk" // request power role swap to sink
	CmdSwapToSource     = "SWSr" // request power role swap to source
	CmdClearDeadBattery = "DBfg" // clear dead-battery flag
	CmdSendSourceCaps   = "SSrC" // resend source capabilities
	CmdSetPowerState    = "SSPS" // set the system power state (1 byte)

	CmdTimeout = 500 * time.Millisecond
)

// Bus is the slice of drivers/apple/i2c.Bus required by CD321x.
type Bus interface {
	ReadReg(ctx context.Context, addr, reg byte, n int) ([]byte, error)
	Write(ctx context.Context, addr byte, data []byte) error
}

// Config identifies the I2C bus and 7-bit address of a CD3217 controller.
type Config struct {
	Bus  string
	Addr byte
}

// Status is the decoded RegStatus register.
type Status struct {
	PlugPresent bool
	UpsideDown  bool
	PowerSource bool
	DataDFP     bool
	Raw         uint32
}

// Contract is the decoded negotiated USB-PD fixed-supply contract (RegActiveContractPDO).
type Contract struct {
	VoltageMV int
	CurrentMA int
	RawPDO    uint32
}

// Controller is the published service for one CD3217 port controller.
type Controller struct {
	mu   sync.Mutex
	bus  Bus
	addr byte
}

// New creates a Controller on bus at 7-bit I2C address addr.
func New(bus Bus, addr byte) *Controller {
	return &Controller{bus: bus, addr: addr}
}

func (c *Controller) writeTI(ctx context.Context, reg byte, data []byte) error {
	if len(data) > 64 {
		return fmt.Errorf("cd321x: payload %d exceeds 64 bytes", len(data))
	}
	pkt := make([]byte, 2+len(data))
	pkt[0] = reg
	pkt[1] = byte(len(data))
	copy(pkt[2:], data)
	return c.bus.Write(ctx, c.addr, pkt)
}

// Mode returns the 4-character operating mode (e.g. "APP ", "PTCH", "BOOT").
func (c *Controller) Mode(ctx context.Context) (string, error) {
	b, err := c.bus.ReadReg(ctx, c.addr, RegMode, 4)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Version returns the 32-bit firmware version register.
func (c *Controller) Version(ctx context.Context) (uint32, error) {
	b, err := c.bus.ReadReg(ctx, c.addr, RegVersion, 4)
	if err != nil {
		return 0, err
	}
	if len(b) < 4 {
		return 0, errors.New("cd321x: short version read")
	}
	return binary.LittleEndian.Uint32(b), nil
}

// Status reads and decodes RegStatus (0x1a).
func (c *Controller) Status(ctx context.Context) (Status, error) {
	b, err := c.bus.ReadReg(ctx, c.addr, RegStatus, 4)
	if err != nil {
		return Status{}, err
	}
	if len(b) < 4 {
		return Status{}, errors.New("cd321x: short status read")
	}
	raw := binary.LittleEndian.Uint32(b)
	return Status{
		PlugPresent: raw&StatusPlugPresent != 0,
		UpsideDown:  raw&StatusUpsideDown != 0,
		PowerSource: raw&StatusPowerSource != 0,
		DataDFP:     raw&StatusDataRoleDFP != 0,
		Raw:         raw,
	}, nil
}

// ActiveContract reads and decodes the active USB-PD fixed-supply PDO (0x34).
func (c *Controller) ActiveContract(ctx context.Context) (Contract, error) {
	b, err := c.bus.ReadReg(ctx, c.addr, RegActiveContractPDO, 4)
	if err != nil {
		return Contract{}, err
	}
	if len(b) < 4 {
		return Contract{}, errors.New("cd321x: short PDO read")
	}
	pdo := binary.LittleEndian.Uint32(b)
	if pdo == 0 {
		return Contract{}, nil
	}
	// Fixed Supply PDO (bits 31:30 == 00): voltage in 50 mV [19:10], current in 10 mA [9:0].
	mv := int((pdo>>10)&0x3ff) * 50
	ma := int(pdo&0x3ff) * 10
	return Contract{VoltageMV: mv, CurrentMA: ma, RawPDO: pdo}, nil
}

// Exec4CC executes a 4-character command (e.g. "SWdP", "DBfg") on CMD1/DATA1,
// waiting until CMD1 clears to zero (or returning an error on "!CMD" / timeout).
func (c *Controller) Exec4CC(ctx context.Context, cmd string, in []byte, outLen int) ([]byte, error) {
	if len(cmd) != 4 {
		return nil, fmt.Errorf("cd321x: command %q must be 4 bytes", cmd)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(in) > 0 {
		if err := c.writeTI(ctx, RegData1, in); err != nil {
			return nil, err
		}
	}
	if err := c.writeTI(ctx, RegCmd1, []byte(cmd)); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(CmdTimeout)
	for {
		b, err := c.bus.ReadReg(ctx, c.addr, RegCmd1, 4)
		if err != nil {
			return nil, err
		}
		if len(b) == 4 {
			if b[0] == 0 && b[1] == 0 && b[2] == 0 && b[3] == 0 {
				break
			}
			if string(b) == "!CMD" {
				return nil, fmt.Errorf("cd321x: command %q rejected (!CMD)", cmd)
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("cd321x: command %q timed out", cmd)
		}
		t := time.NewTimer(2 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		}
	}
	if outLen <= 0 {
		return nil, nil
	}
	return c.bus.ReadReg(ctx, c.addr, RegData1, outLen)
}

// SwapDataRole requests a USB-C data role swap (DFP <-> UFP).
func (c *Controller) SwapDataRole(ctx context.Context) error {
	_, err := c.Exec4CC(ctx, CmdSwapDataRole, nil, 0)
	return err
}

// SwapPowerRole requests a USB-C power role swap to source (true) or sink (false).
func (c *Controller) SwapPowerRole(ctx context.Context, toSource bool) error {
	cmd := CmdSwapToSink
	if toSource {
		cmd = CmdSwapToSource
	}
	_, err := c.Exec4CC(ctx, cmd, nil, 0)
	return err
}

// ClearDeadBattery executes DBfg to clear the dead-battery boot flag.
func (c *Controller) ClearDeadBattery(ctx context.Context) error {
	_, err := c.Exec4CC(ctx, CmdClearDeadBattery, nil, 0)
	return err
}

// PowerUp puts the controller in S0, the running system's state, and
// returns the one it was in. The boot chain leaves it lower, where it sees
// chargers and other computers but not a device that needs power from us
// (Linux: cd321x_switch_power_state; m1n1: tps6598x_powerup).
func (c *Controller) PowerUp(ctx context.Context) (was byte, err error) {
	b, err := c.bus.ReadReg(ctx, c.addr, RegPowerState, 1)
	if err != nil || len(b) < 1 {
		return 0, fmt.Errorf("cd321x: power state: %v", err)
	}
	if was = b[0]; was == 0 {
		return 0, nil
	}
	if _, err := c.Exec4CC(ctx, CmdSetPowerState, []byte{0}, 0); err != nil {
		return was, err
	}
	if b, err = c.bus.ReadReg(ctx, c.addr, RegPowerState, 1); err != nil || len(b) < 1 || b[0] != 0 {
		return was, fmt.Errorf("cd321x: power state is %v after asking for S0 (%v)", b, err)
	}
	return was, nil
}

// Devices reports live USB-C port status and PD contract for lsdev.
func (c *Controller) Devices() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	mode, err := c.Mode(ctx)
	if err != nil {
		return []string{fmt.Sprintf("CD321x @%#02x: %v", c.addr, err)}
	}
	st, err := c.Status(ctx)
	if err != nil {
		return []string{fmt.Sprintf("CD321x @%#02x (%s): %v", c.addr, mode, err)}
	}
	if !st.PlugPresent {
		return []string{fmt.Sprintf("CD321x @%#02x (%s): unplugged", c.addr, mode)}
	}
	drole := "UFP"
	if st.DataDFP {
		drole = "DFP"
	}
	prole := "sink"
	if st.PowerSource {
		prole = "source"
	}
	line := fmt.Sprintf("CD321x @%#02x (%s): plugged (%s/%s)", c.addr, mode, drole, prole)
	if con, err := c.ActiveContract(ctx); err == nil && con.VoltageMV > 0 {
		line += fmt.Sprintf(", PD %d.%dV/%d.%02dA",
			con.VoltageMV/1000, (con.VoltageMV%1000)/100, con.CurrentMA/1000, (con.CurrentMA%1000)/10)
	}
	return []string{line}
}

// Drivers returns device drivers for all CD321x/TPS6598x compatible strings.
func Drivers() []dev.Driver {
	return []dev.Driver{driverFor(Compatible), driverFor(CompatibleTI), driverFor(CompatibleUSBC)}
}

func driverFor(compat string) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(Config)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("cd321x: no configuration from the board")
		}
		v, err := d.Lookup(ctx, c.Bus)
		if err != nil {
			return err
		}
		bus, ok := v.(Bus)
		if !ok {
			return fmt.Errorf("cd321x: %s is not an I2C bus", c.Bus)
		}
		ctl := New(bus, c.Addr)
		if was, err := ctl.PowerUp(ctx); err != nil {
			d.Logf("%v", err) // it still reports chargers and computers
		} else {
			d.Logf("power state S%d, now S0", was)
		}
		d.Ready(ctl)
		<-ctx.Done()
		return nil
	}}
}
