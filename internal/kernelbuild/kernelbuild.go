// Package kernelbuild is how the bare-metal kernel is built: the boards'
// link addresses, the go command's environment and arguments. A host's
// godev (cmd/godev) and GoDeep's own shell (build image, apps/sh) both take
// them from here, so a kernel GoDeep builds is the one a host would build.
package kernelbuild

import (
	"strconv"
	"strings"
)

// Board is a bare-metal board's link addresses (board/*/mem.go) and tags.
type Board struct {
	TextStart, RAMBase, Tags string
}

// Boards are the bare-metal boards.
var Boards = map[string]Board{
	// board/virt (Parallels): TEXT_START = RAM base (0x40000000) + 0x10000
	"virt": {"0x40010000", "0x40000000", ""},
	// board/applem1: RAM at DRAM base (1 TB) + 4 GB, kernel 1 MB in
	// (entry_arm64.s IMAGE_BASE = TEXT_START - 0x1000)
	"applem1": {"0x10100100000", "0x10100000000", "applem1"},
}

// Fresh is the kernel's -fresh link flag: the go command's packages are
// reset for each go command, and its tools' for each run of a tool
// (cmd/internal/fresh.GoCommand in the toolchain; cmd/go/inproc).
const Fresh = "cmd/go/invoke;cmd/compile/invoke,cmd/asm/invoke,cmd/link/invoke"

// CommitFile, in the source tree make toolchain-sync writes, holds the
// short commit the tree was made from: the tree has no .git.
const CommitFile = "COMMIT"

// ExtrasFile, beside the two trees in the archive make toolchain-sync writes,
// lists the files git doesn't have (keys, firmware, generated sources), one
// path in the archive on each line. A build of a checkout takes them from the
// archive.
const ExtrasFile = "EXTRAS"

// RAM is the board's RAM base as a number (tools/mkimage).
func (b Board) RAM() (uint64, error) { return strconv.ParseUint(b.RAMBase, 0, 64) }

// BuildTags are the kernel's build tags; extra is GODEEP_TAGS, or b.Tags.
func BuildTags(extra string) string {
	if extra == "" {
		return "tamago"
	}
	return extra + ",tamago"
}

// Env is the environment for the GOOS=godeep toolchain, without GOROOT.
// preemptibleloops: a preemption check on every loop back-edge, so
// stop-the-world and the 10 ms timeslice reach a busy core.
func Env() []string {
	return []string{"GOOS=godeep", "GOARCH=arm64", "GOEXPERIMENT=simd,preemptibleloops"}
}

// LinkFlags is -ldflags for the kernel. base replaces the board's own flags
// when it is not empty (GODEEP_LDFLAGS).
func (b Board) LinkFlags(base, commit string) string {
	if base == "" {
		base = "-s -w -T " + b.TextStart + " -R 0x1000"
	}
	if commit = strings.TrimSpace(commit); commit != "" {
		base += " -X godeep/kernel.Commit=" + commit
	}
	return base + " -fresh=" + Fresh
}

// CompileFlags is -gcflags for a build inside godeep, where the packages
// being linked are all in memory: the kernel is linked without debug
// information (-w), so the compiler need not write it, a quarter of them.
const CompileFlags = "all=-dwarf=false"
