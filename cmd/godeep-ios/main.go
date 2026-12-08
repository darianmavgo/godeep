//go:build ios && cgo

// Command godeep-ios is compiled as a C static archive (-buildmode=c-archive)
// and packaged into GoDeepCore.xcframework for the iOS SwiftUI app.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"sync"
	"time"
	"unsafe"

	"godeep/board/hosted"
	"godeep/kernel"
)

var (
	embMu sync.Mutex
	emb   *hosted.Embedded
)

//export GoDeepStart
func GoDeepStart(dataDir *C.char, hostDir *C.char) *C.char {
	embMu.Lock()
	defer embMu.Unlock()
	if emb != nil {
		return nil
	}
	cfg := hosted.EmbeddedConfig{
		Info: "hosted/ios (in-process)",
	}
	if dataDir != nil {
		cfg.DataDir = C.GoString(dataDir)
	}
	if hostDir != nil {
		cfg.HostDir = C.GoString(hostDir)
	}
	e, err := hosted.StartEmbedded(context.Background(), cfg, kernel.Boot)
	if err != nil {
		return C.CString(err.Error())
	}
	emb = e
	return nil
}

//export GoDeepConnect
func GoDeepConnect() C.int {
	embMu.Lock()
	e := emb
	embMu.Unlock()
	if e == nil {
		return -1
	}
	fd, err := e.ConnectFD()
	if err != nil {
		return -1
	}
	return C.int(fd)
}

//export GoDeepStop
func GoDeepStop() C.int {
	embMu.Lock()
	e := emb
	emb = nil
	embMu.Unlock()
	if e == nil {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := e.Stop(ctx); err != nil {
		return -1
	}
	return 0
}

//export GoDeepVersion
func GoDeepVersion() *C.char {
	return C.CString(kernel.Version)
}

//export GoDeepFreeString
func GoDeepFreeString(p *C.char) {
	if p != nil {
		C.free(unsafe.Pointer(p))
	}
}

func main() {}
