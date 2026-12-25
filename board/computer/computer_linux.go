package computer

import "golang.org/x/sys/unix"

func memory() uint64 {
	var s unix.Sysinfo_t
	if unix.Sysinfo(&s) != nil {
		return 0
	}
	return uint64(s.Totalram) * uint64(s.Unit)
}

// Chromium says none on Linux.
func systemVersion() string { return "" }

func systemColor(string) (uint32, bool) { return 0, false }
