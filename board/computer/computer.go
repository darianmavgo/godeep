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

// Color is a colour of the system's own look by its CSS name in small letters
// (linktext), as Chromium takes it from Windows for light pages
// (ui/color/win/css_system_color_mixer_win.cc). Other systems have none.
func Color(name string) (rgb uint32, ok bool) { return systemColor(name) }
