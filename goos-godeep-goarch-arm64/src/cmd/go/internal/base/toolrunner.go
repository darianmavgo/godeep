// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package base

import (
	"context"
	"go/build"
	"io"
	"path/filepath"
	"strings"
)

// A ToolRunner runs the tool name (compile, asm, link) with arguments
// args (args[0] is the tool's path) in directory dir, with env added to
// the environment, writing its output to out. A program that holds the
// tools itself sets one: the godeep kernel, which has no processes to
// start them in.
type ToolRunner func(name, dir string, env, args []string, out io.Writer) error

var (
	toolRunner ToolRunner
	toolNames  map[string]bool
)

// SetToolRunner makes run the way to run the tools named.
func SetToolRunner(tools []string, run ToolRunner) {
	toolRunner, toolNames = run, map[string]bool{}
	for _, t := range tools {
		toolNames[t] = true
	}
}

// RunsTool reports whether the tool name is run by the ToolRunner.
func RunsTool(name string) bool { return toolRunner != nil && toolNames[name] }

// ToolToRun returns the name of the tool path is, when it is one the
// ToolRunner runs.
func ToolToRun(path string) (string, bool) {
	if toolRunner == nil || filepath.Dir(path) != filepath.Clean(build.ToolDir) {
		return "", false
	}
	name := strings.TrimSuffix(filepath.Base(path), ".exe")
	return name, toolNames[name]
}

// RunTool runs a tool with the ToolRunner.
func RunTool(name, dir string, env, args []string, out io.Writer) error {
	return toolRunner(name, dir, env, args, out)
}

// A ProgramRunner runs a program the go command built: a test binary, or
// go run's. args[0] is its path; it runs in dir with the environment env,
// writes its output to out, and ends when ctx does. The godeep kernel sets
// one: it has no processes, and runs WebAssembly.
type ProgramRunner func(ctx context.Context, dir string, env, args []string, in io.Reader, out io.Writer) error

var programRunner ProgramRunner

// SetProgramRunner makes run the way to run built programs.
func SetProgramRunner(run ProgramRunner) { programRunner = run }

// RunsPrograms reports whether a ProgramRunner runs built programs.
func RunsPrograms() bool { return programRunner != nil }

// RunProgram runs a built program with the ProgramRunner.
func RunProgram(ctx context.Context, dir string, env, args []string, in io.Reader, out io.Writer) error {
	return programRunner(ctx, dir, env, args, in, out)
}
