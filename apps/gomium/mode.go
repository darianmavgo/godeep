package gomium

import (
	"context"

	"godeep/board/computer"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/mode"
)

// ModeHere is the browser mode called name, or the chosen one, with what it
// asks of the computer.
func ModeHere(ctx context.Context, st *settings.Store, name string) (*mode.Mode, error) {
	m, err := st.BrowserMode(ctx, name)
	if m == nil {
		return m, err
	}
	total, _, _ := st.Space()
	return m.On(mode.Computer{Memory: computer.Memory(), System: computer.SystemVersion(), Disk: total}), err
}
