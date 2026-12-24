// Package computer asks the computer that this program runs on what it is:
// how much memory it has, and which version of its system. Zero and "" mean
// that it can't be asked.
package computer

// Memory is the physical memory in bytes.
func Memory() uint64 { return memory() }

// SystemVersion is the system's version as Chromium tells it to servers
// (components/embedder_support/user_agent_utils.cc, GetPlatformVersion): on
// Windows that of the UniversalApiContract, on macOS its own.
func SystemVersion() string { return systemVersion() }
