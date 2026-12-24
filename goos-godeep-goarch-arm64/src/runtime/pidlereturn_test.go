// Copyright 2026 The godeep Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package runtime_test

import (
	"runtime"
	"testing"
	"time"
)

// A P that was off the idle list while a stop of the world or a safe-point
// round began, and that goes back because no M can be had, must not be waited
// for: nothing runs on it.
func TestReturnIdleP(t *testing.T) {
	if runtime.NumCPU() < 4 {
		t.Skip("needs 4 processors")
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	for name, stop := range map[string]bool{"stop the world": true, "safe-point round": false} {
		t.Run(name, func(t *testing.T) {
			tried := 0
			for i := 0; i < 1000 && tried < 100; i++ {
				time.Sleep(100 * time.Microsecond) // for the others to go idle
				ended := make(chan struct{})
				go func() { runtime.IdlePRound(stop); close(ended) }()
				found, waitedFor := runtime.ReturnIdleP(stop)
				if waitedFor {
					t.Fatal("the P is on the idle list and still waited for")
				}
				select {
				case <-ended:
				case <-time.After(10 * time.Second):
					t.Fatal("it doesn't end")
				}
				if found {
					tried++
				}
			}
			if tried == 0 {
				t.Fatal("no P was idle")
			}
		})
	}
}
