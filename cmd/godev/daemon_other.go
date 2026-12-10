//go:build !linux && !darwin

package godev

// stopDaemon: on Windows, win11-install stops the old godeep.exe itself.
func stopDaemon() error { return nil }
