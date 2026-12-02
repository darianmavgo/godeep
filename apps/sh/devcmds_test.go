package sh

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/tty"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestRebootWithoutDevice(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := dev.NewManager(proc.NewTable(), nil, nil)
	m.Start(ctx, nil)
	term := tty.New(make(chan byte), &syncBuf{}, false)
	defer term.Close()
	if err := reboot(ctx, Env{TTY: term, Dev: m}, nil, nil); err == nil || !strings.Contains(err.Error(), "no reboot device") {
		t.Fatalf("err = %v", err)
	}
}
