package gomium

import (
	"context"

	"godeep/pkg/settings"
)

// VP9 reports whether a computer's own video decoder may have VP9, and so
// whether pages in a mode with H.264 hear that they can stream it. A mode
// without H.264 offers it anyway, and software decodes it. Unless someone
// chose, it follows the machine. Where software decodes all video, as on
// Windows, it is on. Where hardware decodes H.264, on the Mac, it is off since
// 2026-12-24: the M1 Pro reset itself twice that night while Gomium played VP9
// on its decoder (drivers/apple/avd), which H.264 has never done, and sites
// (YouTube) send H.264 if they hear that there is no VP9. Until the cause is
// found this turns it on, for windows opened afterwards:
//
//	settings set pkg.godeep/apps/gomium vp9 true
//
// media.vp9 in the table of browser settings says this for each platform.
func VP9(ctx context.Context, st *settings.Store, hardware bool) bool {
	if st != nil {
		if on, ok, err := settings.ForPackage[bool](st, ConfigPackage).Get(ctx, "vp9"); err == nil && ok {
			return on
		}
	}
	return !hardware
}
