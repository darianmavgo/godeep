// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep

package net

// InterfaceTableFunc, if set by the kernel network stack, returns active
// interfaces on GOOS=godeep.
var InterfaceTableFunc func(ifindex int) ([]Interface, error)

// InterfaceAddrTableFunc, if set by the kernel network stack, returns
// addresses for an interface (or all interfaces when ifi is nil).
var InterfaceAddrTableFunc func(ifi *Interface) ([]Addr, error)

func interfaceTable(ifindex int) ([]Interface, error) {
	if InterfaceTableFunc != nil {
		return InterfaceTableFunc(ifindex)
	}
	return nil, nil
}

func interfaceAddrTable(ifi *Interface) ([]Addr, error) {
	if InterfaceAddrTableFunc != nil {
		return InterfaceAddrTableFunc(ifi)
	}
	return nil, nil
}

func interfaceMulticastAddrTable(ifi *Interface) ([]Addr, error) {
	return nil, nil
}
