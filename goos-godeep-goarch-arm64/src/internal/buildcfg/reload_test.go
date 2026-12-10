// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package buildcfg

import (
	"slices"
	"testing"
)

// TestReload: Reload follows the environment. (Other tests here change
// it without putting it back, so this one sets what it reads.)
func TestReload(t *testing.T) {
	t.Cleanup(Reload)
	for _, v := range []string{"GO386", "GOAMD64", "GOARM", "GOMIPS", "GOMIPS64", "GOPPC64", "GORISCV64", "GOWASM", "GOFIPS140"} {
		t.Setenv(v, "")
	}
	t.Setenv("GOOS", "linux")
	t.Setenv("GOARCH", "arm64")
	t.Setenv("GOARM64", "v8.1")
	t.Setenv("GOEXPERIMENT", "")
	Reload()
	if GOOS != "linux" || GOARCH != "arm64" || GOARM64.Version != "v8.1" || !GOARM64.LSE || Error != nil {
		t.Fatalf("Reload: %s/%s GOARM64=%v err=%v", GOOS, GOARCH, GOARM64, Error)
	}
	if !slices.Contains(ToolTags, "arm64.v8.1") || slices.Contains(ToolTags, "arm64.v8.2") {
		t.Fatalf("ToolTags %v: want arm64.v8.0 and v8.1 only", ToolTags)
	}
	t.Setenv("GOOS", "plan9")
	t.Setenv("GOARCH", "amd64")
	t.Setenv("GOAMD64", "v3")
	Reload()
	if GOOS != "plan9" || GOARCH != "amd64" || GOAMD64 != 3 || !FramePointerEnabled || Error != nil {
		t.Fatalf("after Reload: %s/%s GOAMD64=v%d fp=%v err=%v", GOOS, GOARCH, GOAMD64, FramePointerEnabled, Error)
	}
	if !slices.Contains(ToolTags, "amd64.v3") {
		t.Fatalf("ToolTags %v lack amd64.v3", ToolTags)
	}
	t.Setenv("GOARCH", "arm64")
	t.Setenv("GOARM64", "v7")
	Reload()
	if Error == nil {
		t.Fatalf("GOARM64=v7: no error")
	}
}
