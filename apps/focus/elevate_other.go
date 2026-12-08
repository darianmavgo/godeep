//go:build !godeep && ((!linux && !darwin) || ios)

package focus

import (
	"context"
	"os"
)

func elevateHosts(context.Context, string, []string) (bool, error) {
	return false, os.ErrPermission
}
