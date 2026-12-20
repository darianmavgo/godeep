//go:build godeep

package isatty

func IsTerminal(fd uintptr) bool { return false }

func IsCygwinTerminal(fd uintptr) bool { return false }
