//go:build !windows

package gomium

import "gioui.org/io/event"

func handleOf(event.Event) (h uintptr, ok bool) { return 0, false }

func setWindowIcon(uintptr) {}
