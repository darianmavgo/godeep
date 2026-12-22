//go:build !windows

package main

// limitMemory relies on watchMemory alone outside Windows.
func limitMemory(uintptr) error { return nil }
