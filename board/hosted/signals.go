//go:build !godeep && !js

package hosted

import (
	"os"
	"syscall"
)

// shutdownSignals power godeep off: SIGTERM (`kill <pid>`) and SIGHUP
// (closing the terminal).
var shutdownSignals = []os.Signal{syscall.SIGTERM, syscall.SIGHUP}
