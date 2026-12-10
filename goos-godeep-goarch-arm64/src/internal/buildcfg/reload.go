// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package buildcfg

import "os"

// Reload reads the configuration from the environment again, as the
// package does when the program starts. The godeep kernel runs the go
// command's compile, asm and link inside the go command's process
// (cmd/internal/fresh), where the go command sets the environment for
// its target after this package started; each tool calls Reload first,
// as a process of it would start with that environment.
//
// Keep in step with the variables of cfg.go and exp.go, in their order
// of initialisation.
func Reload() {
	Error = nil
	GOROOT = os.Getenv("GOROOT")
	GOARCH = envOr("GOARCH", defaultGOARCH)
	GOOS = envOr("GOOS", defaultGOOS)
	GO386 = envOr("GO386", DefaultGO386)
	GOAMD64 = goamd64()
	GOARM = goarm()
	GOARM64 = goarm64()
	GOMIPS = gomips()
	GOMIPS64 = gomips64()
	GOPPC64 = goppc64()
	GORISCV64 = goriscv64()
	GOWASM = gowasm()
	Experiment = ExperimentFlags{}
	if flags, err := ParseGOEXPERIMENT(GOOS, GOARCH, envOr("GOEXPERIMENT", defaultGOEXPERIMENT)); err != nil {
		Error = err
	} else {
		Experiment = *flags
	}
	ToolTags = toolTags()
	GO_LDSO = defaultGO_LDSO
	GOFIPS140 = gofips140()
	FramePointerEnabled = GOARCH == "amd64" || GOARCH == "arm64"
}
