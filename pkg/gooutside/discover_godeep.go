//go:build godeep

package gooutside

import (
	"context"
	"fmt"
	"net"

	"godeep/kernel/cap"
)

func listenShareUDP(ctx context.Context, netCap cap.Net, preferredPort int) (net.PacketConn, error) {
	n, err := cap.Ready(ctx, netCap)
	if err != nil {
		return nil, err
	}
	if preferredPort > 0 {
		if pc, err := cap.ListenPacket(ctx, n, "udp4", fmt.Sprintf(":%d", preferredPort)); err == nil {
			return pc, nil
		}
	}
	return cap.ListenPacket(ctx, n, "udp4", ":0")
}

func listenDiscoveryUDP(ctx context.Context, netCap cap.Net, port int) (net.PacketConn, error) {
	n, err := cap.Ready(ctx, netCap)
	if err != nil {
		return nil, err
	}
	return cap.ListenPacket(ctx, n, "udp4", fmt.Sprintf(":%d", port))
}
