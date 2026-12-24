package kernel

import (
	"strings"
	"testing"
	"time"

	"godeep/kernel/klog"
)

func TestLastWords(t *testing.T) {
	s := &logSaver{log: klog.New(nil, 1<<20), clock: func() time.Time { return time.Date(2026, 12, 24, 1, 32, 10, 0, time.UTC) }}
	for i := range 2000 {
		s.log.Printf("line %d", i)
	}
	got := string(s.lastWords([]byte("\nfatal error: found bad pointer in Go heap\n\ngoroutine 7 [running]:\n")))
	if !strings.HasPrefix(got, "godeep "+Commit+" died of a fatal error at 2026-12-24T01:32:10Z\n\nfatal error: found bad pointer in Go heap\n\ngoroutine 7 [running]:\n\nThe end of the log:\n[") {
		t.Errorf("it starts %q", got[:min(len(got), 300)])
	}
	if !strings.HasSuffix(got, "line 1999\n") || len(got) > 9000 {
		t.Errorf("%d bytes, ending %q", len(got), got[len(got)-40:])
	}
}
