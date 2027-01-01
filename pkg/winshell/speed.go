package winshell

import (
	"strings"
	"time"
)

func unixSecondsUTC(sec int64) string {
	return time.Unix(sec, 0).UTC().Format("2006-01-02 15:04:05")
}

// protectedSystemProcesses are critical OS/kernel/audio/GoDeep processes that
// EcoQoS and `kill` must never touch.
var protectedSystemProcesses = map[string]bool{
	"system":                    true,
	"registry":                  true,
	"smss.exe":                  true,
	"csrss.exe":                 true,
	"wininit.exe":               true,
	"services.exe":              true,
	"lsass.exe":                 true,
	"winlogon.exe":              true,
	"dwm.exe":                   true,
	"svchost.exe":               true,
	"fontdrvhost.exe":           true,
	"audiodg.exe":               true,
	"explorer.exe":              true,
	"godeep.exe":                true,
	"godeep-hosted.exe":         true,
	"godeepui.exe":              true,
	"memory compression":        true,
	"secure system":             true,
	"system idle process":       true,
}

// IsProtectedProcess reports whether a process name or PID must be shielded
// from EcoQoS throttling and quick-kill commands.
func IsProtectedProcess(pid uint32, name string) bool {
	if pid <= 4 {
		return true
	}
	return protectedSystemProcesses[strings.ToLower(strings.TrimSpace(name))]
}

// SelectEcoCandidates determines which PIDs should receive EcoQoS (throttle) vs
// be restored to full speed (restore), based on which processes have only
// minimized windows vs at least one visible/foreground window.
func SelectEcoCandidates(windows []WindowInfo, procs []ProcessInfo, currentEco map[uint32]bool) (throttle []uint32, restore []uint32) {
	hasVisible := make(map[uint32]bool)
	hasMinimized := make(map[uint32]bool)
	for _, w := range windows {
		if w.PID == 0 || w.Cloaked || w.ToolWindow {
			continue
		}
		if strings.TrimSpace(w.Title) == "" {
			continue
		}
		if w.Minimized {
			hasMinimized[w.PID] = true
		} else {
			hasVisible[w.PID] = true
		}
	}

	procName := make(map[uint32]string, len(procs))
	for _, p := range procs {
		procName[p.PID] = p.Name
	}

	for pid := range hasMinimized {
		if hasVisible[pid] || IsProtectedProcess(pid, procName[pid]) {
			continue
		}
		if !currentEco[pid] {
			throttle = append(throttle, pid)
		}
	}
	for pid := range currentEco {
		if hasVisible[pid] || !hasMinimized[pid] {
			restore = append(restore, pid)
		}
	}
	return throttle, restore
}
