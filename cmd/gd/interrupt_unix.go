//go:build unix

package main

import (
	"os"
	"syscall"
)

// interrupt asks a program to stop (SIGINT), as air's send_interrupt did.
func interrupt(p *os.Process) { p.Signal(syscall.SIGINT) }
