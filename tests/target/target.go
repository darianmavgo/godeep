// Package target holds what the real-environment tests share: the GoDeep
// VM's serial console, ssh, Parallels (prlctl), and the parsing of the
// in-guest selftest's report. docs/Testing.md: which tests run where.
//
//	tests/parallels  go test -tags parallels ./tests/parallels/   the GoDeep VM (make check-parallels)
//	tests/omarchy    go test -tags omarchy ./tests/omarchy/       Omarchy on this Mac (make check-omarchy)
//	tests/native     go test -tags native ./tests/native/         a native godeep boot's report (make check-native)
//
// Nothing here stands in for hardware: it talks to the real VM, the real
// machine, or reads what a real boot wrote (CLAUDE.md, "No fake hardware").
package target

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RepoRoot walks up from the working directory to go.mod: tests run in
// their package directory, but make, bin/ and the kit live at the root.
func RepoRoot() (string, error) {
	d, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d, nil
		}
		p := filepath.Dir(d)
		if p == d {
			return "", errors.New("no go.mod above the working directory")
		}
		d = p
	}
}

// ---- the serial console ----------------------------------------------------

// Serial is the VM's serial console (a Unix socket): type a command, wait
// for text in what comes back.
type Serial struct {
	conn net.Conn
	mu   sync.Mutex
	seen bytes.Buffer
	mark int
}

// DialSerial connects to the socket, retrying until timeout (the VM is
// still starting).
func DialSerial(sock string, timeout time.Duration) (*Serial, error) {
	end := time.Now().Add(timeout)
	for {
		c, err := net.Dial("unix", sock)
		if err == nil {
			return &Serial{conn: c}, nil
		}
		if time.Now().After(end) {
			return nil, fmt.Errorf("serial console %s: %v", sock, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (s *Serial) read(d time.Duration) {
	buf := make([]byte, 65536)
	s.conn.SetReadDeadline(time.Now().Add(d))
	n, _ := s.conn.Read(buf)
	s.mu.Lock()
	s.seen.Write(bytes.ReplaceAll(buf[:n], []byte("\r"), nil))
	s.mu.Unlock()
}

// Send types cmd and Enter; Expect looks only at what came after.
func (s *Serial) Send(cmd string) {
	s.mu.Lock()
	s.mark = s.seen.Len()
	s.mu.Unlock()
	fmt.Fprintf(s.conn, "%s\r", cmd)
}

// Expect waits for want after the last Send (or Expect).
func (s *Serial) Expect(want string, timeout time.Duration) bool {
	for end := time.Now().Add(timeout); time.Now().Before(end); {
		s.mu.Lock()
		i := bytes.Index(s.seen.Bytes()[s.mark:], []byte(want))
		if i >= 0 {
			s.mark += i + len(want)
			s.mu.Unlock()
			return true
		}
		s.mu.Unlock()
		s.read(200 * time.Millisecond)
	}
	return false
}

// Prompt gets the shell's attention: Enter until "godeep$" comes back.
func (s *Serial) Prompt(timeout time.Duration) error {
	for end := time.Now().Add(timeout); !s.Expect("godeep$", time.Second); {
		if time.Now().After(end) {
			return errors.New("no shell prompt on the serial console")
		}
		s.Send("")
	}
	return nil
}

// Run types cmd, waits for want (if any) and the next prompt, and returns
// what came back. The error has the console's last lines.
func (s *Serial) Run(cmd, want string, timeout time.Duration) (string, error) {
	s.Send(cmd)
	start := s.mark
	if want != "" && !s.Expect(want, timeout) {
		return s.since(start), fmt.Errorf("%s: didn't see %q\n--- serial ---\n%s", cmd, want, s.Tail(2000))
	}
	if !s.Expect("godeep$", timeout) {
		return s.since(start), fmt.Errorf("%s: no prompt after it\n--- serial ---\n%s", cmd, s.Tail(2000))
	}
	return s.since(start), nil
}

func (s *Serial) since(i int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.seen.Bytes()[min(i, s.seen.Len()):])
}

// Tail is the last n bytes of the console.
func (s *Serial) Tail(n int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.seen.Bytes()
	return string(b[max(0, len(b)-n):])
}

func (s *Serial) Close() error { return s.conn.Close() }

// ---- Parallels -------------------------------------------------------------

// VMIP is the newest DHCP lease for the VM's MAC (as the Makefile's PD_IP).
func VMIP(vm string) (string, error) {
	out, err := exec.Command("prlctl", "list", "-i", vm).Output()
	if err != nil {
		return "", fmt.Errorf("prlctl list -i %s: %v", vm, err)
	}
	m := regexp.MustCompile(`net0 .*mac=([0-9A-Fa-f]+)`).FindSubmatch(out)
	if m == nil {
		return "", fmt.Errorf("%s: no net0 MAC", vm)
	}
	mac := strings.ToLower(string(m[1]))
	leases, err := os.ReadFile("/Library/Preferences/Parallels/parallels_dhcp_leases")
	if err != nil {
		return "", err
	}
	ip := ""
	for _, l := range strings.Split(string(leases), "\n") {
		if strings.Contains(strings.ToLower(l), mac) {
			ip, _, _ = strings.Cut(l, "=")
		}
	}
	if ip == "" {
		return "", fmt.Errorf("no DHCP lease for %s (%s)", vm, mac)
	}
	return ip, nil
}

// VMCPUs is the number of cores the VM has.
func VMCPUs(vm string) (int, error) {
	out, err := exec.Command("prlctl", "list", "-i", vm).Output()
	if err != nil {
		return 0, fmt.Errorf("prlctl list -i %s: %v", vm, err)
	}
	m := regexp.MustCompile(`cpus=(\d+)`).FindSubmatch(out)
	if m == nil {
		return 0, fmt.Errorf("%s: no cpus= in prlctl list -i", vm)
	}
	return strconv.Atoi(string(m[1]))
}

// VMPID is the VM's process (prl_vm_app, named after the VM).
func VMPID(vm string) string {
	out, _ := exec.Command("pgrep", "-f", "prl_vm_app.*"+vm).Output()
	if f := strings.Fields(string(out)); len(f) > 0 {
		return f[0]
	}
	return ""
}

// HostCores is how many host cores the process uses now (ps %cpu / 100).
func HostCores(pid string) float64 {
	out, _ := exec.Command("ps", "-o", "%cpu=", "-p", pid).Output()
	v, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	return v / 100
}

// Capture saves what Parallels shows (prlctl capture) to file.
func Capture(vm, file string) error {
	if out, err := exec.Command("prlctl", "capture", vm, "--file", file).CombinedOutput(); err != nil {
		return fmt.Errorf("prlctl capture: %v %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// ---- ssh -------------------------------------------------------------------

// SSH runs commands in a godeep shell with the dev key (make keys).
type SSH struct {
	IP, Key, Known string
	// Timeout bounds each command (default 2 minutes): a guest that stops
	// answering fails the test instead of hanging it.
	Timeout time.Duration
}

// Run runs cmd; a refused or dropped connection is retried twice.
func (s SSH) Run(cmd string) ([]byte, error) {
	limit := s.Timeout
	if limit == 0 {
		limit = 2 * time.Minute
	}
	var out, errb bytes.Buffer
	var err error
	for try := 0; try < 3; try++ {
		out.Reset()
		errb.Reset()
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		c := exec.CommandContext(ctx, "ssh", "-i", s.Key, "-o", "UserKnownHostsFile="+s.Known, "-o", "StrictHostKeyChecking=no",
			"-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "LogLevel=ERROR", "root@"+s.IP, cmd)
		c.Stdout, c.Stderr = &out, &errb
		err = c.Run()
		timedOut := ctx.Err() != nil
		cancel()
		if err == nil {
			return out.Bytes(), nil
		}
		if timedOut {
			return out.Bytes(), fmt.Errorf("ssh %q: no answer from %s in %v (the guest's sshd or network stopped answering)", cmd, s.IP, limit)
		}
		if _, ok := err.(*exec.ExitError); ok && !strings.Contains(errb.String(), "Connection") {
			break // the command failed: don't retry
		}
		time.Sleep(time.Second)
	}
	return out.Bytes(), fmt.Errorf("ssh %q: %v: %s%s", cmd, err, bytes.TrimSpace(errb.Bytes()), bytes.TrimSpace(out.Bytes()))
}

// Wait retries until ssh answers or d passes.
func (s SSH) Wait(d time.Duration) error {
	end := time.Now().Add(d)
	for {
		_, err := s.Run("true")
		if err == nil {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("no ssh to %s: %v", s.IP, err)
		}
		time.Sleep(2 * time.Second)
	}
}

// ShQuote quotes s for godeep's shell (POSIX single quotes).
func ShQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
