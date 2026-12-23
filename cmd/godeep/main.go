//go:build godeep

// Command godeep is the bare-metal kernel image (GOOS=godeep). The board is
// selected by build tag: board_arm64.go (virt/Parallels) or board_applem1.go (Apple Silicon).
package main

import (
	"context"
	"fmt"
	"runtime"
	"runtime/debug"

	"godeep/kernel"
)

// noGC is set by `make ... NOGC=1` (-ldflags -X main.noGC=1).
var noGC string

func main() {
	if noGC != "" {
		debug.SetGCPercent(-1) // no collections, ever: the heap only grows
	} else if start, end := runtime.MemRegion(); end > start {
		// Soft memory limit (~85% of bare-metal RAM) keeps heavy workloads
		// such as the Go compiler from tripping a hard OOM before GC runs.
		debug.SetMemoryLimit(int64((end - start) * 85 / 100))
	}
	b := newBoard()
	if noGC == "" {
		// again, with the further ranges of RAM the board may have added
		if n := runtime.MemSize(); n > 0 {
			debug.SetMemoryLimit(int64(n * 85 / 100))
		}
	}
	if noGC != "" {
		b.Info += "; garbage collector off (NOGC=1)"
	}
	err := kernel.Boot(context.Background(), b)
	fmt.Fprintf(b.Console.Out, "init exited: %v\n", err)
	select {} // nothing left to run; the Go scheduler idles
}
