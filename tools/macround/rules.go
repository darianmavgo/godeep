//go:build !godeep

package main

import (
	"fmt"
	"regexp"
	"strings"
)

// readers are the commands of godeep's shell that exec lets through: they
// change nothing. Whatever else a round needs is a command of its own here,
// with its checks.
var readers = map[string]bool{
	"cat": true, "ls": true, "ps": true, "uptime": true, "mem": true, "dmesg": true, "date": true, "df": true,
	"lsdev": true, "lsblk": true, "irqstat": true, "ifconfig": true, "which": true, "help": true, "slot": true,
}

// readsOnly says why cmd isn't let through, or nil.
func readsOnly(cmd string) error {
	if strings.ContainsAny(cmd, ";|&<>`$\n\r") && !strings.HasPrefix(cmd, "settings sql ") {
		return fmt.Errorf("exec takes one plain command: %q", cmd)
	}
	w := strings.Fields(cmd)
	if len(w) == 0 {
		return fmt.Errorf("exec: no command")
	}
	switch {
	case w[0] == "slot" && len(w) > 1:
	case w[0] == "cat" && (strings.Contains(cmd, ".db") || strings.Contains(cmd, "id_")): // the database goes only into a backup
	case readers[w[0]]:
		return nil
	case cmd == "look state", cmd == "gomium --signin-log", cmd == "gomium --modes", cmd == "settings ls":
		return nil
	case strings.HasPrefix(cmd, "settings sql "):
		return readsSQL(strings.TrimPrefix(cmd, "settings sql "))
	case w[0] == "selftest" && len(w) == 2 && !loud[w[1]] && regexp.MustCompile(`^Test[A-Za-z0-9]+$`).MatchString(w[1]):
		return nil
	}
	return fmt.Errorf("exec doesn't run %q: it isn't known to only read", cmd)
}

// loud self-tests play or record sound, use the camera or take over the desktop.
var loud = map[string]bool{
	"TestPageSound": true, "TestVideo": true, "TestSound": true, "TestRecord": true, "TestMic": true, "TestCamera": true, "TestDesktop": true,
}

// secretNames are what a query may not show: values of cookies and secrets.
var secretNames = regexp.MustCompile(`(?i)\b(secrets|web_secrets|web_vault_keys|web_logins|web_passwords|web_autofill|claude_auth|grok_auth|ai_auth|antigravity_auth|dev_ssh|tailscale_config)\b`)

func readsSQL(arg string) error {
	q := strings.TrimSpace(arg)
	if len(q) < 2 || q[0] != '"' || q[len(q)-1] != '"' || strings.Contains(q[1:len(q)-1], `"`) {
		return fmt.Errorf(`settings sql takes one query in double quotes: "select ..."`)
	}
	q = q[1 : len(q)-1]
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(q)), "select ") || strings.Contains(q, ";") || strings.ContainsAny(q, "`$") {
		return fmt.Errorf("settings sql: only one select")
	}
	if secretNames.MatchString(q) {
		return fmt.Errorf("settings sql: that table has secrets")
	}
	if regexp.MustCompile(`(?i)\bweb_cook\w*`).MatchString(q) && !regexp.MustCompile(`(?i)^\s*select\s+(count\(\*\)|max\(\w+\)|name|domain|,|\s)+from\b`).MatchString(q) {
		return fmt.Errorf("settings sql: of cookies only names, domains and counts")
	}
	return nil
}

// usedState is the part of `look state` that changes when someone uses the
// Mac: the windows and the terminals. The bar, whose clock goes
// on by itself, comes before.
func usedState(state string) string {
	i := strings.Index(state, `"Pointer"`)
	if i < 0 {
		return state
	}
	var b strings.Builder
	for _, l := range strings.Split(state[i:], "\n") {
		if strings.Contains(l, `"Dim"`) || strings.Contains(l, `"Warmth"`) {
			continue
		}
		b.WriteString(l + "\n")
	}
	return pointerAt.ReplaceAllString(b.String(), "") // a hand on the desk moves it
}

var titleLine = regexp.MustCompile(`"Title": "((?:[^"\\]|\\.)*)"`)

// titles of the windows, the front one last.
func titles(state string) []string {
	var l []string
	for _, m := range titleLine.FindAllStringSubmatch(state, -1) {
		l = append(l, m[1])
	}
	return l
}

// inTerminal says whether the front window is a terminal at its shell.
func inTerminal(state string) bool {
	t := titles(state)
	return len(t) > 0 && strings.HasSuffix(t[len(t)-1], "· sh")
}

func clean(name string) string {
	return regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(strings.Trim(name, ". "), "-")
}

// changed are the packages of the changed files names, as patterns for go test.
func changed(names []string) []string {
	seen := map[string]bool{}
	var l []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		i := strings.LastIndexByte(n, '/')
		if i < 0 || strings.HasPrefix(n, "docs/") || strings.HasPrefix(n, "goos-godeep") || strings.HasPrefix(n, "third_party/") {
			continue
		}
		d := n[:i]
		if j := strings.Index(d+"/", "/testdata/"); j >= 0 {
			d = d[:j]
		}
		if !seen[d] {
			seen[d] = true
			l = append(l, d)
		}
	}
	return l
}

// closes says whether a step of do closes a window or a tab.
func closes(step string) bool {
	k, ok := strings.CutPrefix(step, "key:")
	switch strings.ToLower(k) {
	case "super+q", "super+w", "super+shift+w", "alt+f4":
		return ok
	}
	return false
}

var pointerAt = regexp.MustCompile(`"Pointer": \{\s*"X": -?\d+,\s*"Y": -?\d+\s*\}`)

// gomiumLog is the name of a debug log in /ram, one for each start of Gomium.
var gomiumLog = regexp.MustCompile(`\bgomium-log[-0-9]*\.txt\b`)
