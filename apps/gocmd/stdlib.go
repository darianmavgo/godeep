package gocmd

import "strings"

// needsStdlib reports whether this go invocation reads the standard
// library, so the kernel unpacks the embedded GOROOT before the command
// runs. -C takes a directory. That directory is not the command: the boot
// selftest runs `go -C <dir> build`, and treating the directory as the
// command left /goroot empty (package fmt is not in std).
func needsStdlib(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-C" || a == "--C":
			i++ // the directory
			continue
		case strings.HasPrefix(a, "-C=") || strings.HasPrefix(a, "--C="):
			continue
		case strings.HasPrefix(a, "-"):
			continue
		}
		switch a {
		case "test", "build", "run", "list", "vet", "fmt", "doc", "install", "generate":
			return true
		default:
			return false
		}
	}
	return false
}
