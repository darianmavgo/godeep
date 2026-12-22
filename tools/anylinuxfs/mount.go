package anylinuxfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// NFSServer is a running localhost NFSv3 server backing a macOS mount.
type NFSServer interface {
	Addr() net.Addr
	Close() error
}

// NFSServerFactory creates and starts an NFSv3 server exporting fsys on addr
// (typically "127.0.0.1:0"). Integration wires this to pkg/nfs3.NewServer.
type NFSServerFactory func(fsys fs.FS, addr string) (NFSServer, error)

var (
	nfsFactoryMu sync.RWMutex
	nfsFactory   NFSServerFactory
)

// SetNFSServerFactory installs the NFSv3 server constructor used by `mount`.
func SetNFSServerFactory(fn NFSServerFactory) {
	nfsFactoryMu.Lock()
	defer nfsFactoryMu.Unlock()
	nfsFactory = fn
}

func getNFSServerFactory() NFSServerFactory {
	nfsFactoryMu.RLock()
	defer nfsFactoryMu.RUnlock()
	return nfsFactory
}

// mountConfig holds resolved options for the `mount` subcommand.
type mountConfig struct {
	Device     string
	Subvol     string
	Label      string
	Mountpoint string
	Offset     int64
	Foreground bool
}

func runMount(ctx context.Context, cfg mountConfig, stdout, stderr io.Writer) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("anylinuxfs: macOS NFS mount orchestration is only supported on darwin (current OS: %s)", runtime.GOOS)
	}
	factory := getNFSServerFactory()
	if factory == nil {
		return errors.New("anylinuxfs: NFSv3 server backend is not registered in this build")
	}

	r, f, err := openDevice(cfg.Device)
	if err != nil {
		return err
	}
	defer f.Close()

	fsys, info, err := OpenFS(r, OpenOptions{Subvol: cfg.Subvol, Offset: cfg.Offset})
	if err != nil {
		return err
	}

	label := cfg.Label
	if label == "" {
		label = info.Label
	}
	if label == "" {
		label = cfg.Subvol
	}
	if label == "" {
		label = filepath.Base(cfg.Device)
	}
	label = sanitizeVolumeLabel(label)

	mountpoint := cfg.Mountpoint
	if mountpoint == "" {
		mountpoint = filepath.Join("/Volumes", label)
	}
	absMountpoint, err := filepath.Abs(mountpoint)
	if err != nil {
		return err
	}

	if !cfg.Foreground {
		// Close device handle before spawning the detached mount daemon.
		_ = f.Close()
		cfg.Label = label
		cfg.Mountpoint = absMountpoint
		return spawnBackgroundMount(ctx, cfg, stdout)
	}

	srv, err := factory(fsys, "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("anylinuxfs: start NFSv3 server: %w", err)
	}
	tcpAddr, ok := srv.Addr().(*net.TCPAddr)
	if !ok {
		_ = srv.Close()
		return fmt.Errorf("anylinuxfs: unexpected NFSv3 listener address %T (%v)", srv.Addr(), srv.Addr())
	}
	port := tcpAddr.Port

	createdDir := false
	if _, statErr := os.Stat(absMountpoint); errors.Is(statErr, os.ErrNotExist) {
		if err := os.MkdirAll(absMountpoint, 0o755); err != nil {
			_ = srv.Close()
			return fmt.Errorf("anylinuxfs: create mountpoint %s: %w", absMountpoint, err)
		}
		createdDir = true
	}

	if err := runMountNFS(ctx, absMountpoint, port); err != nil {
		_ = srv.Close()
		if createdDir {
			_ = os.Remove(absMountpoint)
		}
		return err
	}

	var (
		cleanupOnce sync.Once
		cleanupErr  error
		doneCh      = make(chan struct{})
	)
	doCleanup := func() error {
		cleanupOnce.Do(func() {
			defer close(doneCh)
			if err := runDiskutilUnmount(absMountpoint); err != nil {
				cleanupErr = err
			}
			if err := srv.Close(); err != nil && cleanupErr == nil {
				cleanupErr = err
			}
			if createdDir {
				_ = os.Remove(absMountpoint)
			}
		})
		<-doneCh
		return cleanupErr
	}

	status := MountStatus{
		Device:     cfg.Device,
		FSType:     info.Type,
		Subvol:     cfg.Subvol,
		Label:      label,
		Mountpoint: absMountpoint,
		Port:       port,
		PID:        os.Getpid(),
		MountedAt:  time.Now().UTC(),
	}
	ctrl, err := startControlServer(controlDir(), status, doCleanup)
	if err != nil {
		_ = doCleanup()
		return err
	}
	defer ctrl.Close()

	fmt.Fprintf(stdout, "mounted %s (%s) at %s (127.0.0.1:%d, pid %d)\n",
		cfg.Device, info.Type, absMountpoint, port, status.PID)

	select {
	case <-ctx.Done():
		if err := doCleanup(); err != nil {
			fmt.Fprintf(stderr, "anylinuxfs: unmount %s: %v\n", absMountpoint, err)
			return err
		}
		return nil
	case <-doneCh:
		// Triggered by control-socket unmount RPC; wait briefly for response write.
		return cleanupErr
	}
}

func spawnBackgroundMount(ctx context.Context, cfg mountConfig, stdout io.Writer) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("anylinuxfs: locate executable: %w", err)
	}
	args := reexecPrefixArgs(exe)
	args = append(args, "mount", "--foreground", "--name", cfg.Label, "--mountpoint", cfg.Mountpoint)
	if cfg.Subvol != "" {
		args = append(args, "--subvol", cfg.Subvol)
	}
	if cfg.Offset != 0 {
		args = append(args, "--offset", strconv.FormatInt(cfg.Offset, 10))
	}
	args = append(args, cfg.Device)

	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = detachSysProcAttr()
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err == nil {
		cmd.Stdin = devNull
		cmd.Stdout = devNull
		cmd.Stderr = devNull
		defer devNull.Close()
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("anylinuxfs: start background mount: %w", err)
	}

	exitCh := make(chan error, 1)
	go func() { exitCh <- cmd.Wait() }()

	dir := controlDir()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-exitCh:
			if err != nil {
				return fmt.Errorf("anylinuxfs: background mount exited early: %w", err)
			}
			return errors.New("anylinuxfs: background mount exited before registering control socket")
		case <-timeout.C:
			return fmt.Errorf("anylinuxfs: timed out waiting for mount at %s", cfg.Mountpoint)
		case <-ticker.C:
			list, err := queryStatus(dir)
			if err != nil {
				continue
			}
			for _, st := range list {
				if st.Mountpoint == cfg.Mountpoint && st.PID == cmd.Process.Pid {
					fmt.Fprintf(stdout, "mounted %s (%s) at %s (127.0.0.1:%d, pid %d)\n",
						st.Device, st.FSType, st.Mountpoint, st.Port, st.PID)
					return nil
				}
			}
		}
	}
}

// reexecPrefixArgs recovers subcommand prefix arguments when invoked via
// `godeep anylinuxfs ...` (where main_hosted rewrites os.Args[0] to "<exe> anylinuxfs").
func reexecPrefixArgs(exe string) []string {
	if len(os.Args) == 0 {
		return nil
	}
	arg0 := os.Args[0]
	if fields := strings.Fields(arg0); len(fields) > 1 {
		return fields[1:]
	}
	if filepath.Base(exe) == "godeep" {
		return []string{"anylinuxfs"}
	}
	return nil
}

func runMountNFS(ctx context.Context, mountpoint string, port int) error {
	opts := fmt.Sprintf("rdonly,soft,intr,timeo=20,retrans=3,nolocks,vers=3,tcp,noresvport,port=%d,mountport=%d", port, port)
	bin := "mount_nfs"
	if _, err := exec.LookPath(bin); err != nil {
		bin = "/sbin/mount_nfs"
	}
	cmd := exec.CommandContext(ctx, bin, "-o", opts, "127.0.0.1:/", mountpoint)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("anylinuxfs: mount_nfs %s: %w: %s", mountpoint, err, msg)
		}
		return fmt.Errorf("anylinuxfs: mount_nfs %s: %w", mountpoint, err)
	}
	return nil
}

func runDiskutilUnmount(target string) error {
	cmd := exec.Command("diskutil", "unmount", target)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("anylinuxfs: diskutil unmount %s: %w: %s", target, err, msg)
		}
		return fmt.Errorf("anylinuxfs: diskutil unmount %s: %w", target, err)
	}
	return nil
}

func sanitizeVolumeLabel(s string) string {
	s = strings.TrimSpace(s)
	repl := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "\x00", "")
	s = repl.Replace(s)
	if s == "" || s == "." || s == ".." {
		return "linux-volume"
	}
	return s
}
