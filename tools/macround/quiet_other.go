//go:build !windows && !godeep

package main

import "os/exec"

func quietly(*exec.Cmd) {}
