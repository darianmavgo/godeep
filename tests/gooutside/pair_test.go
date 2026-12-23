//go:build !godeep && !gooutside

package pair_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// TestTwoKernels boots two real godeep-hosted processes and has one run a
// shell command on the other over GoOutside. It is not the in-process
// Serve+Dial test in pkg/gooutside.
func TestTwoKernels(t *testing.T) {
	bin := buildHosted(t)

	t.Run("loopback", func(t *testing.T) {
		execEcho(t, bin, "127.0.0.1:0", "", "")
	})

	t.Run("loopback6", func(t *testing.T) {
		needIPv6Loopback(t)
		execEcho(t, bin, "[::1]:0", "", "")
	})

	for _, addr := range []string{"192.0.2.1:9", "[2001:db8::1]:9"} {
		t.Run("off-loopback without keys "+addr, func(t *testing.T) {
			k := startKernel(t, bin, "GODEEP_GOOUTSIDE_ADDR="+addr)
			k.waitFor(t, "gooutside: not listening on "+addr+" without authorized keys", 2*time.Minute)
			if strings.Contains(k.text(), "gooutside: listening on udp") {
				t.Fatalf("listened without keys:\n%s", k.tail())
			}
		})
	}

	for _, family := range []string{"-4", "-6"} {
		t.Run("tailscale"+family, func(t *testing.T) {
			ip := tailscaleIP(t, family)
			priv, auth := writeKeypair(t)
			execEcho(t, bin, net.JoinHostPort(ip, "0"), auth, priv)
		})
	}
}

func needIPv6Loopback(t *testing.T) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "[::1]:0")
	if err != nil {
		t.Skipf("no ::1 loopback: %v", err)
	}
	pc.Close()
}

// execEcho starts a server on listenAddr and a client whose shell runs
// `target sh echo MARK` against the address the server actually bound.
// clientKey and authorized are host files. Empty means no mTLS.
func execEcho(t *testing.T, bin, listenAddr, authorized, clientKey string) {
	t.Helper()
	serverEnv := []string{"GODEEP_GOOUTSIDE_ADDR=" + listenAddr}
	if authorized != "" {
		serverEnv = append(serverEnv, "GODEEP_GOOUTSIDE_KEYS="+authorized)
	}
	server := startKernel(t, bin, serverEnv...)
	addr := listenAddrOf(t, server)
	wantHost, _, _ := net.SplitHostPort(listenAddr)
	gotHost, gotPort, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("listen address %q: %v\n%s", addr, err, server.tail())
	}
	gotIP, wantIP := net.ParseIP(gotHost), net.ParseIP(wantHost)
	if gotPort == "0" || gotIP == nil || !gotIP.Equal(wantIP) {
		t.Fatalf("listening on %s, want host %s and an assigned port\n%s", addr, wantHost, server.tail())
	}
	if authorized == "" && !strings.Contains(server.text(), "0 authorized key") {
		t.Fatalf("server log has no key count:\n%s", server.tail())
	}
	if authorized != "" && !strings.Contains(server.text(), "1 authorized key") {
		t.Fatalf("server did not load the key:\n%s", server.tail())
	}

	clientEnv := []string{"GODEEP_GOOUTSIDE_ADDR=127.0.0.1:0"}
	if clientKey != "" {
		clientEnv = append(clientEnv, "GOOUTSIDE_KEY="+clientKey)
	}
	client := startKernel(t, bin, clientEnv...)
	client.waitFor(t, "godeep$ ", 2*time.Minute)

	mark := fmt.Sprintf("GOOUTSIDE-PAIR-%d", time.Now().UnixNano())
	before := client.text()
	if _, err := io.WriteString(client.in, fmt.Sprintf("target -a %s sh echo %s\n", addr, mark)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		s := client.text()
		got := s
		if strings.HasPrefix(s, before) {
			got = s[len(before):]
		}
		if strings.Contains(got, mark) {
			return
		}
		if strings.Contains(got, "target:") {
			t.Fatalf("target failed:\n%s", client.tail())
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("client never printed %s\nserver:\n%s\nclient:\n%s", mark, server.tail(), client.tail())
}

func listenAddrOf(t *testing.T, k *kernelProc) string {
	t.Helper()
	const pfx = "gooutside: listening on udp "
	s := k.waitFor(t, pfx, 2*time.Minute)
	i := strings.LastIndex(s, pfx)
	rest := s[i+len(pfx):]
	addr, _, _ := strings.Cut(rest, " ")
	if addr == "" {
		t.Fatalf("no listen address in:\n%s", k.tail())
	}
	return addr
}

// tailscaleIP is this host's tailnet address; family is "-4" or "-6".
func tailscaleIP(t *testing.T, family string) string {
	t.Helper()
	out, err := exec.Command("tailscale", "ip", family).Output()
	if err != nil {
		t.Skipf("tailscale ip %s: %v", family, err)
	}
	line := strings.TrimSpace(string(out))
	line, _, _ = strings.Cut(line, "\n")
	ip := net.ParseIP(line)
	if ip == nil || (ip.To4() != nil) != (family == "-4") {
		t.Skipf("tailscale ip %s returned %q", family, strings.TrimSpace(string(out)))
	}
	return ip.String()
}

func writeKeypair(t *testing.T) (privPath, authPath string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	privPath = filepath.Join(dir, "id_ed25519")
	authPath = filepath.Join(dir, "authorized_keys")
	if err := os.WriteFile(privPath, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(authPath, ssh.MarshalAuthorizedKey(signer.PublicKey()), 0o644); err != nil {
		t.Fatal(err)
	}
	return privPath, authPath
}

func buildHosted(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "godeep")
	if runtime.GOOS == "windows" {
		bin += ".exe" // Windows runs a file only by its extension
	}
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/godeep")
	cmd.Dir = moduleRoot(t)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build godeep: %v\n%s", err, out)
	}
	return bin
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

type kernelProc struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	log memLog
}

func startKernel(t *testing.T, bin string, extra ...string) *kernelProc {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(bin, "--headless")
	cmd.Dir = dir
	cmd.Env = testEnv(append(extra, "GODEEP_HOST_DIR="+dir)...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	k := &kernelProc{cmd: cmd, in: stdin}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go io.Copy(&k.log, stdout)
	go io.Copy(&k.log, stderr)
	t.Cleanup(func() { stopKernel(cmd) })
	return k
}

func (k *kernelProc) text() string { return k.log.String() }

func (k *kernelProc) tail() string {
	s := k.text()
	if len(s) > 8000 {
		return s[len(s)-8000:]
	}
	return s
}

func (k *kernelProc) waitFor(t *testing.T, sub string, d time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		s := k.text()
		if strings.Contains(s, sub) {
			return s
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q\n%s", sub, k.tail())
	return ""
}

func testEnv(extra ...string) []string {
	drop := map[string]bool{
		"GODEEP_GOOUTSIDE_ADDR": true,
		"GODEEP_GOOUTSIDE_KEYS": true,
		"GOOUTSIDE_KEY":         true,
		"GOOUTSIDE_ADDR":        true,
		"GODEEP_HCI":            true,
		"GODEEP_HOST_DIR":       true,
		"TARGET":                true,
		"TAILSCALE_PEER":        true,
	}
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if drop[key] {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

func stopKernel(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		cmd.Wait()
		close(done)
	}()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		_ = cmd.Process.Kill() // Windows has no SIGTERM
	}
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
}

type memLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (m *memLog) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.b.Write(p)
}

func (m *memLog) String() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.b.String()
}
