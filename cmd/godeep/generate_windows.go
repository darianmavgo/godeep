//go:build windows && !godeep

package main

// Running `go generate ./cmd/godeep` or `go generate ./...` on Windows builds
// both godeep.exe (Go background tray daemon) and GoDeepUI.exe (C# native UI).
//go:generate go run . godev winapp
