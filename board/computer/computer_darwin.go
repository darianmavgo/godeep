package computer

import (
	"strings"

	"golang.org/x/sys/unix"
)

func memory() uint64 {
	n, _ := unix.SysctlUint64("hw.memsize")
	return n
}

func systemVersion() string {
	v, err := unix.Sysctl("kern.osproductversion")
	if err != nil || v == "" {
		return ""
	}
	for strings.Count(v, ".") < 2 {
		v += ".0"
	}
	return v
}
