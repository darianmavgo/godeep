package xnufb

import (
	"context"
	"errors"
	"image"

	"godeep/kernel/dev"
	"godeep/kernel/gpu"
)

// Compatible is the device-manager name boards register for the boot
// framebuffer. Config: a *Screen makes it the display programs draw on
// (display.go); a bare *FB only publishes the geometry.
const Compatible = "godeep,xnufb"

// Driver publishes the framebuffer, and with a *Screen serves it as a
// gpu.Display.
func Driver() dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		switch c := d.Config.(type) {
		case *Screen:
			if c == nil || c.FB == nil {
				return errors.New("xnufb: no framebuffer")
			}
			d.Ready(screenStatus{status{c.FB}, c.Display()})
		case *FB:
			if c == nil {
				return errors.New("xnufb: no framebuffer")
			}
			d.Ready(status{c})
		default:
			return errors.New("xnufb: no framebuffer")
		}
		<-ctx.Done()
		return nil
	}}
}

type status struct{ f *FB }

func (s status) Devices() []string { return []string{s.f.Status()} }

// screenStatus is the device's service when it is the display.
type screenStatus struct {
	status
	d gpu.Display
}

func (s screenStatus) Size() image.Point { return s.d.Size() }
func (s screenStatus) NewSurface(ctx context.Context, w, h int) (gpu.Surface, error) {
	return s.d.NewSurface(ctx, w, h)
}
func (s screenStatus) Show(ctx context.Context, sf gpu.Surface) error { return s.d.Show(ctx, sf) }

// SnapshotPixels is the screen for debugd's capture.
func (s screenStatus) SnapshotPixels() ([]byte, int, image.Point) {
	return s.d.(*display).SnapshotPixels()
}
