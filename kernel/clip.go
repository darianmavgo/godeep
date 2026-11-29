package kernel

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"time"

	"godeep/kernel/cap"
	"godeep/kernel/proc"
)

const hostClipdAddr = "10.211.55.2:5641"

type clipboardHooker interface {
	SetClipboard(onCopy func([]byte), fetch func() []byte)
}

// wireHostClipboard bridges console Cmd+C / Cmd+V with tools/clipd on the
// Parallels macOS host when the board has both a console input handler and a
// network stack.
func wireHostClipboard(ctx context.Context, tab *proc.Table, netCap cap.Net, input InputHandler) {
	if netCap == nil || input == nil {
		return
	}
	hook, ok := input.(clipboardHooker)
	if !ok {
		return
	}

	client := &http.Client{
		Timeout: 1 * time.Second,
		Transport: &http.Transport{
			DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
				n, err := cap.Ready(dctx, netCap)
				if err != nil {
					return nil, err
				}
				return n.Dial(dctx, network, addr)
			},
		},
	}

	// Copy requests are queued and sent by a background kthread so mouse-up
	// and Cmd+C never stall the input goroutine.
	copies := make(chan []byte, 4)
	tab.Spawn(ctx, 0, proc.Spec{
		Name: "clipd",
		Main: func(pctx context.Context, _ *proc.Proc) error {
			for {
				select {
				case <-pctx.Done():
					return nil
				case data := <-copies:
					rctx, cancel := context.WithTimeout(pctx, 1*time.Second)
					req, err := http.NewRequestWithContext(rctx, http.MethodPost, "http://"+hostClipdAddr+"/clip", bytes.NewReader(data))
					if err == nil {
						if resp, err := client.Do(req); err == nil {
							resp.Body.Close()
						}
					}
					cancel()
				}
			}
		},
	})

	onCopy := func(data []byte) {
		cp := append([]byte(nil), data...)
		select {
		case copies <- cp:
		default:
		}
	}

	fetch := func() []byte {
		rctx, cancel := context.WithTimeout(ctx, 1*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(rctx, http.MethodGet, "http://"+hostClipdAddr+"/clip", nil)
		if err != nil {
			return nil
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return nil
		}
		return b
	}

	hook.SetClipboard(onCopy, fetch)
}
