//go:build !unix

package godev

import "os"

// interrupt: no SIGINT here, so it is killed.
func interrupt(p *os.Process) { p.Kill() }
