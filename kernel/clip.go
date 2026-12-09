package kernel

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"godeep/kernel/cap"
	"godeep/kernel/proc"
)

const hostClipdAddr = "10.211.55.2:5641"

type clipboardHooker interface {
	SetClipboard(onCopy func([]byte), fetch func() []byte)
}

// wireHostClipboard bridges console Cmd+C / Cmd+V with clip and tools/clipd on
// the Parallels macOS host when the board has a console input handler.
func wireHostClipboard(ctx context.Context, tab *proc.Table, netCap cap.Net, input InputHandler, clip cap.Clipboard) {
	if input == nil {
		return
	}
	hook, ok := input.(clipboardHooker)
	if !ok {
		return
	}

	var client *http.Client
	if netCap != nil {
		client = &http.Client{
			Timeout: 250 * time.Millisecond,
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
						rctx, cancel := context.WithTimeout(pctx, 250*time.Millisecond)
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
			if clip != nil {
				clip.Set(data)
			}
			cp := append([]byte(nil), data...)
			select {
			case copies <- cp:
			default:
			}
		}

		fetch := func() []byte {
			if n, err := cap.Ready(ctx, netCap); err == nil && isParallelsNet(n) {
				rctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
				req, err := http.NewRequestWithContext(rctx, http.MethodGet, "http://"+hostClipdAddr+"/clip", nil)
				if err == nil {
					if resp, err := client.Do(req); err == nil {
						if resp.StatusCode == http.StatusOK {
							b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
							resp.Body.Close()
							cancel()
							if err == nil {
								if clip != nil {
									clip.Set(b)
								}
								return b
							}
						} else {
							resp.Body.Close()
						}
					}
				}
				cancel()
			}
			if clip != nil {
				return clip.Get()
			}
			return nil
		}

		hook.SetClipboard(onCopy, fetch)
		return
	}

	hook.SetClipboard(func(data []byte) {
		if clip != nil {
			clip.Set(data)
		}
	}, func() []byte {
		if clip != nil {
			return clip.Get()
		}
		return nil
	})
}

func isParallelsNet(cap.Net) bool {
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
