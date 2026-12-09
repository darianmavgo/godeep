//go:build godeep

package gooutside

import "net"

func joinDiscoveryGroup(net.PacketConn) {}

func sendMulticast(net.PacketConn, int, []byte) {}
