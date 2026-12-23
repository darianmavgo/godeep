package dev

import (
	"context"
	"strings"
	"testing"
)

func TestDriverSource(t *testing.T) {
	const c = "test,source"
	Register(Driver{Compatible: c, Run: func(context.Context, *Device) error { return nil }})
	defer delete(drivers, c)
	if s := DriverSource(c); !strings.HasPrefix(s, "kernel/dev/source_test.go:") {
		t.Errorf("source %q", s)
	}
	if s := DriverSource("test,none"); s != "" {
		t.Errorf("no driver, but %q", s)
	}
}
