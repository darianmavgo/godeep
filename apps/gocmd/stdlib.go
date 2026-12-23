package gocmd

import "strings"

// subcommand is the go command's subcommand in args. -C takes a directory.
// That directory is not the command: the boot selftest runs
// `go -C <dir> build`, and treating the directory as the command left
// /goroot empty (package fmt is not in std).
func subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-C" || a == "--C":
			i++ // the directory
		case strings.HasPrefix(a, "-"):
		default:
			return a
		}
	}
	return ""
}

// needsStdlib reports whether this go invocation reads the standard
// library, so the kernel unpacks the embedded GOROOT before the command
// runs.
func needsStdlib(args []string) bool {
	switch subcommand(args) {
	case "test", "build", "run", "list", "vet", "fmt", "doc", "install", "generate":
		return true
	}
	return false
}

// runsProgram reports whether this go invocation starts what it builds.
// The kernel has no processes to start it in, and runs it as WebAssembly.
func runsProgram(args []string) bool {
	sub := subcommand(args)
	return sub == "test" || sub == "run"
}
