package xnufb

import (
	"context"
	"errors"

	"godeep/kernel/dev"
)

// Compatible is the device-manager name boards register for the boot
// framebuffer (Config: the *FB).
const Compatible = "godeep,xnufb"

// Driver publishes the framebuffer's geometry. It does not draw; the
// console writes the same bytes.
func Driver() dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		f, ok := d.Config.(*FB)
		if !ok || f == nil {
			return errors.New("xnufb: no framebuffer")
		}
		d.Ready(status{f})
		<-ctx.Done()
		return nil
	}}
}

type status struct{ f *FB }

func (s status) Devices() []string { return []string{s.f.Status()} }
