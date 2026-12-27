package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"godeep/kernel/cap"
	"godeep/kernel/proc"
)

// defaultClipdAddr is the macOS host gateway on Parallels' shared network.
const defaultClipdAddr = "10.211.55.2:5641"

func init() {
	builtins["pbpaste"] = builtin{"pbpaste [HOST:PORT]: print the macOS host clipboard (via tools/clipd)", pbpasteCmd}
	builtins["pbcopy"] = builtin{"pbcopy [HOST:PORT]: copy stdin to the macOS host clipboard (via tools/clipd)", pbcopyCmd}
}

func clipClient(env Env, timeout time.Duration) (*http.Client, error) {
	if env.Net == nil {
		return nil, errors.New("no network on this board")
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return env.Net.Dial(ctx, network, addr)
			},
		},
	}, nil
}

func explicitClipAddr(args []string) string {
	if len(args) > 0 && args[0] != "" {
		return args[0]
	}
	return ""
}

func onParallelsSubnet(Env) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if strings.HasPrefix(a.String(), "10.211.55.") {
			return true
		}
	}
	return false
}

func fetchHostClipboard(ctx context.Context, env Env, addr string, timeout time.Duration) ([]byte, error) {
	c, err := clipClient(env, timeout)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/clip", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("clipd: %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func setHostClipboard(ctx context.Context, env Env, addr string, data []byte, timeout time.Duration) error {
	c, err := clipClient(env, timeout)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/clip", bytes.NewReader(data))
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("clipd: %s", resp.Status)
	}
	return nil
}

func copyClipboard(ctx context.Context, env Env, explicitAddr string, data []byte) error {
	if env.Clipboard != nil {
		env.Clipboard.Set(data)
	}
	recordClipHistory(ctx, env, data)
	if HostClipboardWrite != nil && len(data) > 0 {
		HostClipboardWrite(string(data))
	}
	if explicitAddr != "" {
		return setHostClipboard(ctx, env, explicitAddr, data, 3*time.Second)
	}
	if onParallelsSubnet(env) {
		rctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		_ = setHostClipboard(rctx, env, defaultClipdAddr, data, 250*time.Millisecond)
		cancel()
	}
	return nil
}

func pasteClipboard(ctx context.Context, env Env, explicitAddr string) ([]byte, error) {
	if explicitAddr != "" {
		return fetchHostClipboard(ctx, env, explicitAddr, 3*time.Second)
	}
	if onParallelsSubnet(env) {
		rctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		data, err := fetchHostClipboard(rctx, env, defaultClipdAddr, 250*time.Millisecond)
		cancel()
		if err == nil {
			if env.Clipboard != nil {
				env.Clipboard.Set(data)
			}
			return data, nil
		}
	}
	if env.Clipboard != nil {
		return env.Clipboard.Get(), nil
	}
	return nil, errors.New("clipboard empty")
}

func pbpasteCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	data, err := pasteClipboard(ctx, env, explicitClipAddr(args))
	if err != nil {
		return err
	}
	_, err = env.out().Write(data)
	return err
}

func pbcopyCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	var data []byte
	var err error
	if env.In != nil {
		data, err = io.ReadAll(io.LimitReader(env.In, 4<<20))
	} else if len(args) > 0 && !strings.Contains(args[0], ":") {
		data = []byte(strings.Join(args, " "))
		args = nil
	} else if p != nil && p.Stdin != nil {
		data, err = io.ReadAll(io.LimitReader(p.Stdin, 4<<20))
	}
	if err != nil {
		return err
	}
	return copyClipboard(ctx, env, explicitClipAddr(args), data)
}

// Unused import guard for cap in case future callers need cap.Net directly.
var _ cap.Net
