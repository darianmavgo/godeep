//go:build godeep && arm64 && applem1

package applem1

import (
	"context"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"godeep/kernel"
	"godeep/kernel/proc"
)

// imageBase is where the Image begins (IMAGE_BASE in entry_arm64.s).
const imageBase = 0x101000ff000

var panelReports = make(chan string, 8)

// panelCrashed is told what the panel's firmware reports of its crash.
func panelCrashed(message string) {
	select {
	case panelReports <- message:
	default:
	}
}

// selfRestart lets the kernel restart, once, after the panel's firmware
// crashed (panelcrash.go).
func selfRestart(bootargs string) *kernel.SelfRestart {
	start, end := runtime.TextRegion()
	return &kernel.SelfRestart{
		Off:    selfRestartOff(bootargs),
		Code:   unsafe.Slice((*byte)(unsafe.Pointer(uintptr(start))), int(end-start)),
		CodeAt: int64(start) - imageBase,
		Fault: func(ctx context.Context, get func(context.Context, string) (any, error)) (string, error) {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			up := make(chan error, 1)
			proc.Kthread("panel", func() {
				_, err := get(ctx, "dcp0")
				up <- err
			})
			var settled <-chan time.Time
			for {
				select {
				case m := <-panelReports:
					if isPanelCrash(m) {
						return "the panel's firmware crashed: " + m, nil
					}
				case err := <-up:
					if err != nil {
						return "", fmt.Errorf("dcp0: %w", err)
					}
					settled = time.After(3 * time.Second) // it has crashed just after its HELLO, too
				case <-settled:
					return "", nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}
		},
	}
}
