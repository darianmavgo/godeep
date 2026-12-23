package dev

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
)

// DriverSource is where the driver this build registered for compatible is:
// its Run function's file in the repository, and line. "" without one.
func DriverSource(compatible string) string {
	d, ok := drivers[compatible]
	if !ok || d.Run == nil {
		return ""
	}
	f := runtime.FuncForPC(reflect.ValueOf(d.Run).Pointer())
	if f == nil {
		return ""
	}
	file, line := f.FileLine(f.Entry())
	_, here, _, _ := runtime.Caller(0)
	return fmt.Sprintf("%s:%d", strings.TrimPrefix(file, strings.TrimSuffix(here, "kernel/dev/source.go")), line)
}
