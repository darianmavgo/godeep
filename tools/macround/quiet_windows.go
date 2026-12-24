package main

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
)

const belowNormal = 0x4000 // BELOW_NORMAL_PRIORITY_CLASS, which its children get too

// quietly has c leave most of the PC to a game that runs on it.
func quietly(c *exec.Cmd) {
	out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq RocketLeague.exe", "/NH").Output()
	if err != nil || !strings.Contains(string(out), "RocketLeague") {
		return
	}
	if c.Env == nil {
		c.Env = os.Environ()
	}
	c.Env = append(c.Env, "GOMAXPROCS=3")
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: belowNormal}
	say("quietly: a game is running")
}
