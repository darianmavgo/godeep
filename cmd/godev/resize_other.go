//go:build !unix

package godev

import "golang.org/x/crypto/ssh"

// watchResize: no SIGWINCH here; the pty keeps the size it started with.
func watchResize(int, *ssh.Session) (stop func()) { return func() {} }
