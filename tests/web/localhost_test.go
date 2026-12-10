//go:build web

package web

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// A service listening on a localhost port is something a web page can
// try to reach (an <img> or a script's request to http://127.0.0.1:PORT),
// so every one is flagged for review: listeners on loopback, and those on
// every interface, which answer on loopback too. The test fails while
// there are any, listing each with its process.

// listener is one listening socket.
type listener struct {
	proto string // tcp, tcp6, udp, udp6
	ip    net.IP
	port  int
	pid   int    // 0: not known (another user's process)
	proc  string // its command name
}

func (l listener) String() string {
	who := "process not known (another user's?)"
	if l.pid > 0 {
		who = fmt.Sprintf("%s (pid %d)", l.proc, l.pid)
	}
	where := "localhost"
	if l.ip.IsUnspecified() {
		where = "every interface, localhost too"
	}
	return fmt.Sprintf("%s %s: %s, on %s", l.proto, net.JoinHostPort(l.ip.String(), strconv.Itoa(l.port)), who, where)
}

func TestWebLocalhostListeners(t *testing.T) {
	var (
		ls  []listener
		err error
	)
	switch runtime.GOOS {
	case "linux":
		ls, err = linuxListeners()
	case "darwin":
		ls, err = lsofListeners()
	case "windows":
		ls, err = netstatListeners()
	default:
		t.Skipf("no way to list listening sockets on %s yet", runtime.GOOS)
	}
	if err != nil {
		t.Fatalf("listing listening sockets: %v", err)
	}
	var local []listener
	for _, l := range ls {
		if l.ip.IsLoopback() || l.ip.IsUnspecified() {
			local = append(local, l)
		}
	}
	sort.Slice(local, func(i, j int) bool {
		if local[i].port != local[j].port {
			return local[i].port < local[j].port
		}
		return local[i].proto < local[j].proto
	})
	t.Logf("%d listening sockets, %d reachable on localhost", len(ls), len(local))
	for _, l := range local {
		t.Errorf("REVIEW: %s", l)
	}
}

// linuxListeners reads /proc/net/{tcp,tcp6,udp,udp6} and finds each
// socket's process through /proc/PID/fd.
func linuxListeners() ([]listener, error) {
	owners := socketOwners()
	var out []listener
	for _, proto := range []string{"tcp", "tcp6", "udp", "udp6"} {
		f, err := os.Open("/proc/net/" + proto)
		if err != nil {
			if os.IsNotExist(err) {
				continue // no IPv6
			}
			return nil, err
		}
		sc := bufio.NewScanner(f)
		sc.Scan() // the header
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			if len(fs) < 10 {
				continue
			}
			// TCP: 0A is LISTEN. UDP: 07 (unconnected) is a bound socket.
			if (strings.HasPrefix(proto, "tcp") && fs[3] != "0A") || (strings.HasPrefix(proto, "udp") && fs[3] != "07") {
				continue
			}
			ip, port, err := procAddr(fs[1])
			if err != nil {
				return nil, fmt.Errorf("/proc/net/%s: %q: %v", proto, fs[1], err)
			}
			l := listener{proto: proto, ip: ip, port: port}
			if o, ok := owners[fs[9]]; ok {
				l.pid, l.proc = o.pid, o.name
			}
			out = append(out, l)
		}
		f.Close()
		if err := sc.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// procAddr reads /proc/net's "0100007F:1F90": the address in 32-bit words
// in the host's order (little-endian here), then the port in hex.
func procAddr(s string) (net.IP, int, error) {
	a, p, ok := strings.Cut(s, ":")
	if !ok {
		return nil, 0, fmt.Errorf("no port")
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return nil, 0, err
	}
	raw, err := hex.DecodeString(a)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return nil, 0, fmt.Errorf("bad address")
	}
	ip := make(net.IP, len(raw))
	for w := 0; w < len(raw); w += 4 {
		ip[w], ip[w+1], ip[w+2], ip[w+3] = raw[w+3], raw[w+2], raw[w+1], raw[w]
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4 // ::ffff:127.0.0.1 is 127.0.0.1
	}
	return ip, int(port), nil
}

type owner struct {
	pid  int
	name string
}

// socketOwners maps socket inodes to the processes holding them (only
// processes this user may look into).
func socketOwners() map[string]owner {
	m := map[string]owner{}
	dirs, _ := filepath.Glob("/proc/[0-9]*/fd")
	for _, d := range dirs {
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(d)))
		fds, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		name := ""
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(d, fd.Name()))
			if err != nil || !strings.HasPrefix(link, "socket:[") {
				continue
			}
			if name == "" {
				b, _ := os.ReadFile(filepath.Join(filepath.Dir(d), "comm"))
				name = strings.TrimSpace(string(b))
			}
			m[strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")] = owner{pid, name}
		}
	}
	return m
}

// lsofListeners is macOS: lsof's listening TCP sockets and bound UDP ones.
// Not run yet: this test has only run on Linux.
func lsofListeners() ([]listener, error) {
	b, err := exec.Command("lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-iUDP").Output()
	if err != nil && len(b) == 0 {
		return nil, err
	}
	var out []listener
	for _, line := range strings.Split(string(b), "\n")[1:] {
		fs := strings.Fields(line)
		if len(fs) < 9 {
			continue
		}
		pid, _ := strconv.Atoi(fs[1])
		proto := strings.ToLower(fs[7]) // TCP / UDP
		if fs[4] == "IPv6" {
			proto += "6"
		}
		addr := fs[8]
		host, port, err := net.SplitHostPort(strings.Replace(addr, "*", "0.0.0.0", 1))
		if err != nil {
			continue
		}
		p, _ := strconv.Atoi(port)
		ip := net.ParseIP(strings.Trim(host, "[]"))
		if ip == nil {
			continue
		}
		out = append(out, listener{proto: proto, ip: ip, port: p, pid: pid, proc: fs[0]})
	}
	return out, nil
}

// netstatListeners is Windows: netstat -ano's LISTENING TCP sockets.
// Not run yet: this test has only run on Linux.
func netstatListeners() ([]listener, error) {
	b, err := exec.Command("netstat", "-ano", "-p", "TCP").Output()
	if err != nil {
		return nil, err
	}
	var out []listener
	for _, line := range strings.Split(string(b), "\n") {
		fs := strings.Fields(line)
		if len(fs) < 5 || fs[3] != "LISTENING" {
			continue
		}
		host, port, err := net.SplitHostPort(fs[1])
		if err != nil {
			continue
		}
		p, _ := strconv.Atoi(port)
		pid, _ := strconv.Atoi(fs[4])
		out = append(out, listener{proto: "tcp", ip: net.ParseIP(strings.Trim(host, "[]")), port: p, pid: pid, proc: "pid " + fs[4]})
	}
	return out, nil
}
