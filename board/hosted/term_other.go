//go:build !linux && !godeep

package hosted

import "os"

// hostTerm is a no-op off Linux: those consoles stay in the host's cooked
// mode. Linux takes the terminal raw in term_linux.go.
type hostTerm struct {
	echo    bool
	size    func() (int, int)
	resized <-chan [2]int
	restore func()
}

func adoptHostTerminal(_, _ *os.File) hostTerm {
	return hostTerm{restore: func() {}}
}
