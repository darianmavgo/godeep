//go:build !(unix || windows)

package platform

import (
	"errors"
	"runtime/godeep"
)

// The code segments of wazero's compiler come from the board's executable
// pool (arch/arm64 ExecPool, mapped NormalExec).

var errUnsupported = errors.New("no executable memory on this board")

func munmapCodeSegment(code []byte) error {
	if godeep.FreeExec == nil {
		return errUnsupported
	}
	return godeep.FreeExec(code)
}

func mmapCodeSegment(size int) ([]byte, error) {
	if godeep.AllocExec == nil {
		return nil, errUnsupported
	}
	return godeep.AllocExec(size)
}

func MprotectCodeSegment(b []byte) error {
	if godeep.ProtectExec == nil {
		return errUnsupported
	}
	return godeep.ProtectExec(b)
}
