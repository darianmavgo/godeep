// Package hci runs godeep's Bluetooth host (net/bluetooth) on a
// controller's HCI transport as a device: the BCM4387's PCIe rings on the
// Mac (drivers/broadcom/btbcm calls Serve), or a transport a board hands
// over in a Node's Config (Linux's HCI user channel in the hosted build).
package hci

import (
	"context"
	"fmt"

	"godeep/kernel/dev"
	"godeep/net/bluetooth"
)

// Compatible matches a Node whose Config is a Spec.
const Compatible = "godeep,hci-transport"

// Spec is a board-provided controller.
type Spec struct {
	Name      string // "hci0"
	Transport bluetooth.Transport
	Setup     func(ctx context.Context, h *bluetooth.Host) error // vendor init; nil if none
}

func init() {
	dev.Register(dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		s, ok := d.Config.(Spec)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return fmt.Errorf("%s: no HCI transport", d.Name)
		}
		return Serve(ctx, d, bluetooth.Config{Transport: s.Transport, Setup: s.Setup, Name: s.Name})
	}})
}

// Serve runs a Bluetooth host on cfg's transport as d's service (shell:
// bt; inputd finds its mice) until ctx ends or the controller fails.
func Serve(ctx context.Context, d *dev.Device, cfg bluetooth.Config) error {
	cfg.Go = d.Proc.Go
	cfg.Logf = d.Logf
	if cfg.Name == "" {
		cfg.Name = d.Name
	}
	h := bluetooth.NewHost(cfg)
	d.Ready(h)
	return h.Run(ctx)
}
