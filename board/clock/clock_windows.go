package clock

import (
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// time.Now goes in steps of half a millisecond to two on Windows, and what a server on
// the same machine answers takes less. The performance counter counts tenths of
// microseconds.
var (
	counter = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
	perSec  = func() (n int64) {
		_, _, _ = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&n)))
		return n
	}()
	fine struct {
		sync.Mutex
		at    time.Time // the counter was at count then
		count int64
	}
)

// Now is the time as finely as the machine knows it. It is time.Now, at most a step of
// that clock later: up to 16 ms, but mostly under 2.
func Now() time.Time {
	now := time.Now()
	var count int64
	if ok, _, _ := counter.Call(uintptr(unsafe.Pointer(&count))); ok == 0 || perSec <= 0 {
		return now
	}
	fine.Lock()
	defer fine.Unlock()
	d := count - fine.count
	t := fine.at.Add(time.Duration(d/perSec)*time.Second + time.Duration(d%perSec*int64(time.Second)/perSec))
	if off := t.Sub(now); fine.at.IsZero() || off < 0 || off > 100*time.Millisecond { // the two clocks don't go alike for ever
		fine.at, fine.count = now, count
		return now
	}
	return t
}
