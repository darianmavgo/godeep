//go:build !godeep

package gooutside

import (
	"context"
	"fmt"
	"net"

	"godeep/kernel/cap"
)

func listenShareUDP(ctx context.Context, _ cap.Net, preferredPort int) (net.PacketConn, error) {
	if preferredPort > 0 {
		if pc, err := net.ListenPacket("udp4", fmt.Sprintf("0.0.0.0:%d", preferredPort)); err == nil {
			context.AfterFunc(ctx, func() { _ = pc.Close() })
			return pc, nil
		}
	}
	pc, err := net.ListenPacket("udp4", "0.0.0.0:0")
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { _ = pc.Close() })
	return pc, nil
}

func listenDiscoveryUDP(ctx context.Context, _ cap.Net, port int) (net.PacketConn, error) {
	lc := net.ListenConfig{Control: reuseSocketControl}
	pc, err := lc.ListenPacket(ctx, "udp4", formatListenPortAddr(port))
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { _ = pc.Close() })
	return pc, nil
}
