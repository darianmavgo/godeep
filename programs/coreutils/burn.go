package coreutils

import (
	"context"
	"crypto/sha256"
	"fmt"
	"runtime"
	"strconv"
	"sync/atomic"
	"time"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{Name: "burn", Usage: "burn [-tight] [GOROUTINES] [SECONDS]: hash on N goroutines (4) for S seconds (3), print MB/s (-tight: unyielding loop to test async preemption)", Main: burn})
}

// burn keeps N goroutines busy with SHA-256 (or a tight unyielding integer loop
// with -tight) and reports the total rate.
func burn(ctx context.Context, p *proc.Proc) error {
	args := p.Args
	tight := false
	if len(args) > 0 && args[0] == "-tight" {
		tight = true
		args = args[1:]
	}
	n, secs := 4, 3.0
	if len(args) > 0 {
		v, err := strconv.Atoi(args[0])
		if err != nil || v < 1 || v > 1024 {
			return fmt.Errorf("bad GOROUTINES %q", args[0])
		}
		n = v
	}
	if len(args) > 1 {
		v, err := strconv.ParseFloat(args[1], 64)
		if err != nil || v <= 0 {
			return fmt.Errorf("bad SECONDS %q", args[1])
		}
		secs = v
	}
	run, cancel := context.WithTimeout(ctx, time.Duration(secs*float64(time.Second)))
	defer cancel()
	var bytes atomic.Int64
	var stop atomic.Bool
	p.Go(func(context.Context) {
		<-run.Done()
		stop.Store(true)
	})
	done := make(chan struct{}, n)
	start := time.Now()
	for i := 0; i < n; i++ {
		if tight {
			p.Go(func(context.Context) {
				defer func() { done <- struct{}{} }()
				var acc uint64 = uint64(i) + 1
				var iters int64
				for !stop.Load() {
					// Pure unyielding loop: no calls, no allocations, no Gosched.
					for k := 0; k < 100000; k++ {
						acc = acc*6364136223846793005 + 1442695040888963407
					}
					iters += 100000
				}
				bytes.Add(iters + int64(acc&1))
			})
			continue
		}
		p.Go(func(context.Context) { // run ends with the Proc's ctx too
			defer func() { done <- struct{}{} }()
			buf := make([]byte, 64<<10)
			buf[0] = byte(i)
			for run.Err() == nil {
				s := sha256.Sum256(buf)
				copy(buf, s[:])
				bytes.Add(int64(len(buf)))
				runtime.Gosched()
			}
		})
	}
	for i := 0; i < n; i++ {
		<-done
	}
	el := time.Since(start).Seconds()
	if tight {
		_, err := fmt.Fprintf(p.Stdout, "burn -tight: %d goroutines, %.1f Miter/s\n", n, float64(bytes.Load())/el/1e6)
		return err
	}
	_, err := fmt.Fprintf(p.Stdout, "burn: %d goroutines, %.1f MB/s\n", n, float64(bytes.Load())/el/1e6)
	return err
}
