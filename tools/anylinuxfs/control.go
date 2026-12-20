package anylinuxfs

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	controlPrefix = "anylinuxfs-"
	controlSuffix = ".sock"
	controlTimeout = 5 * time.Second
)

// MountStatus describes an active anylinuxfs mount reported over its Unix control socket.
type MountStatus struct {
	ID         string    `json:"id"`
	Device     string    `json:"device"`
	FSType     string    `json:"fs_type"`
	Subvol     string    `json:"subvol,omitempty"`
	Label      string    `json:"label"`
	Mountpoint string    `json:"mountpoint"`
	Port       int       `json:"port"`
	PID        int       `json:"pid"`
	MountedAt  time.Time `json:"mounted_at"`
	SocketPath string    `json:"socket_path,omitempty"`
}

type controlRequest struct {
	Action string `json:"action"`
}

type controlResponse struct {
	OK     bool         `json:"ok"`
	Error  string       `json:"error,omitempty"`
	Status *MountStatus `json:"status,omitempty"`
}

func controlDir() string {
	if dir := os.Getenv("GODEEP_ANYLINUXFS_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), "godeep")
}

func newMountID() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

type controlServer struct {
	status    MountStatus
	ln        net.Listener
	path      string
	onUnmount func() error

	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func startControlServer(dir string, status MountStatus, onUnmount func() error) (*controlServer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("anylinuxfs: create control dir %s: %w", dir, err)
	}
	if status.ID == "" {
		id, err := newMountID()
		if err != nil {
			return nil, fmt.Errorf("anylinuxfs: generate mount id: %w", err)
		}
		status.ID = id
	}
	sockPath := filepath.Join(dir, controlPrefix+status.ID+controlSuffix)
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("anylinuxfs: listen control socket %s: %w", sockPath, err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return nil, fmt.Errorf("anylinuxfs: chmod control socket %s: %w", sockPath, err)
	}
	status.SocketPath = sockPath
	s := &controlServer{
		status:    status,
		ln:        ln,
		path:      sockPath,
		onUnmount: onUnmount,
	}
	s.wg.Add(1)
	go s.serve()
	return s, nil
}

func (s *controlServer) serve() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer c.Close()
			s.handleConn(c)
		}(conn)
	}
}

func (s *controlServer) handleConn(conn net.Conn) {
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var req controlRequest
	if err := json.Unmarshal(line, &req); err != nil {
		_ = writeJSONLine(conn, controlResponse{OK: false, Error: "invalid request: " + err.Error()})
		return
	}
	switch req.Action {
	case "status":
		st := s.status
		_ = writeJSONLine(conn, controlResponse{OK: true, Status: &st})
	case "unmount":
		if s.onUnmount != nil {
			if err := s.onUnmount(); err != nil {
				_ = writeJSONLine(conn, controlResponse{OK: false, Error: err.Error()})
				return
			}
		}
		_ = writeJSONLine(conn, controlResponse{OK: true})
	default:
		_ = writeJSONLine(conn, controlResponse{OK: false, Error: fmt.Sprintf("unknown action %q", req.Action)})
	}
}

func (s *controlServer) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	err := s.ln.Close()
	_ = os.Remove(s.path)
	s.wg.Wait()
	return err
}

func writeJSONLine(conn net.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = conn.Write(b)
	return err
}

func callControlSocket(sockPath string, action string) (*controlResponse, error) {
	dialer := net.Dialer{Timeout: controlTimeout}
	conn, err := dialer.Dial("unix", sockPath)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))
	if err := writeJSONLine(conn, controlRequest{Action: action}); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, err
	}
	var resp controlResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, fmt.Errorf("anylinuxfs: invalid control response from %s: %w", sockPath, err)
	}
	return &resp, nil
}

func queryStatus(dir string) ([]MountStatus, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []MountStatus
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, controlPrefix) || !strings.HasSuffix(name, controlSuffix) {
			continue
		}
		sockPath := filepath.Join(dir, name)
		resp, err := callControlSocket(sockPath, "status")
		if err != nil || !resp.OK || resp.Status == nil {
			continue
		}
		st := *resp.Status
		st.SocketPath = sockPath
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Mountpoint != out[j].Mountpoint {
			return out[i].Mountpoint < out[j].Mountpoint
		}
		return out[i].Device < out[j].Device
	})
	return out, nil
}

func requestUnmount(sockPath string) error {
	resp, err := callControlSocket(sockPath, "unmount")
	if err != nil {
		return err
	}
	if !resp.OK {
		if resp.Error == "" {
			return errors.New("anylinuxfs: unmount failed")
		}
		return errors.New(resp.Error)
	}
	return nil
}
