//go:build linux && !godeep

package hosted

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"

	"godeep/drivers/bluetooth/hci"
	"godeep/kernel/dev"
)

// hciDevices gives godeep the host's Bluetooth controller when GODEEP_HCI
// names it ("hci0"), through Linux's HCI user channel: godeep's own
// Bluetooth host then drives the real controller, with Linux's out of the
// way. The channel needs CAP_NET_ADMIN (sudo, or setcap on the binary) and
// the adapter powered off in BlueZ (bluetoothctl power off), which drops
// Linux's own Bluetooth connections until godeep exits.
func hciDevices() []dev.Node {
	name := os.Getenv("GODEEP_HCI")
	if name == "" {
		return nil
	}
	n := dev.Node{Name: "bt0", Compatible: hci.Compatible}
	t, err := openHCIUser(name)
	if err != nil {
		n.Config = err
	} else {
		n.Config = hci.Spec{Name: name + " (Linux user channel)", Transport: t}
	}
	return []dev.Node{n}
}

// hciUser is an HCI user-channel socket: each read or write is one H4
// packet, type byte first.
type hciUser struct {
	fd   int
	wmu  sync.Mutex
	once sync.Once
}

func openHCIUser(name string) (*hciUser, error) {
	idx, err := strconv.Atoi(strings.TrimPrefix(name, "hci"))
	if err != nil {
		return nil, fmt.Errorf("GODEEP_HCI=%q: want hciN", name)
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.BTPROTO_HCI)
	if err != nil {
		return nil, fmt.Errorf("%s: socket: %w", name, err)
	}
	if err := unix.Bind(fd, &unix.SockaddrHCI{Dev: uint16(idx), Channel: unix.HCI_CHANNEL_USER}); err != nil {
		unix.Close(fd)
		switch {
		case errors.Is(err, unix.EPERM):
			return nil, fmt.Errorf("%s: user channel needs CAP_NET_ADMIN (sudo setcap cap_net_admin+ep godeep-hosted): %w", name, err)
		case errors.Is(err, unix.EBUSY):
			return nil, fmt.Errorf("%s: busy; power it off in BlueZ first (bluetoothctl power off): %w", name, err)
		}
		return nil, fmt.Errorf("%s: bind user channel: %w", name, err)
	}
	return &hciUser{fd: fd}, nil
}

func (u *hciUser) Send(ctx context.Context, pkt []byte) error {
	u.wmu.Lock()
	defer u.wmu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := unix.Write(u.fd, pkt)
	return err
}

// Recv polls in short slices so a cancelled ctx is noticed promptly.
func (u *hciUser) Recv(ctx context.Context) ([]byte, error) {
	buf := make([]byte, 1100)
	for {
		if err := ctx.Err(); err != nil {
			u.close()
			return nil, err
		}
		fds := []unix.PollFd{{Fd: int32(u.fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, 100)
		if errors.Is(err, unix.EINTR) || n == 0 {
			continue
		}
		if err != nil {
			return nil, err
		}
		if fds[0].Revents&(unix.POLLERR|unix.POLLHUP) != 0 {
			return nil, errors.New("hci user channel closed (adapter removed?)")
		}
		m, err := unix.Read(u.fd, buf)
		if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return append([]byte(nil), buf[:m]...), nil
	}
}

// close releases the controller back to Linux when godeep's host stops.
func (u *hciUser) close() { u.once.Do(func() { unix.Close(u.fd) }) }
