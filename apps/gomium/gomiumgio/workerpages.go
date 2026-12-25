package gomiumgio

import (
	"context"

	"godeep/apps/gomium"
	"godeep/pkg/settings"
)

// noWorkerPages is the user's way back should a site's service worker bring a
// page that Gomium can't show: with worker_pages false in the settings of Gomium,
// a tab gets its pages from the network only.
func (w *Tab) noWorkerPages(ctx context.Context) bool {
	if w.win.saved == nil {
		return false
	}
	on, ok, err := settings.ForPackage[bool](w.win.saved, gomium.ConfigPackage).Get(ctx, "worker_pages")
	return err == nil && ok && !on
}
