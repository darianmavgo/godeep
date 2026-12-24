//go:build godeep

package computer

import "runtime"

// What the board gives to Go: a little less than what is built in.
func memory() uint64 { return uint64(runtime.MemSize()) }

// Godeep says that it is macOS, and there is none here to ask.
func systemVersion() string { return "" }
