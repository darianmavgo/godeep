package godev

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// check lists the machine tests. check-parallels is the VM suite; the other
// check-* targets each need their own machine. `make check` used to run the
// Parallels suite, which hid the rest of this list.

func init() {
	add("check", "list the check-* targets (each one needs a real machine)", func(r *Run, _ []string) error {
		fmt.Print(checkList())
		return nil
	})
	add("check-parallels", "the Parallels tests (boots the VM; REUSE=1, LOOK=0)", func(r *Run, _ []string) error {
		lease, err := acquireParallelsLease(r, "check-parallels")
		if err != nil {
			return err
		}
		defer lease.Release()
		args := []string{"test", "-tags", "parallels", "-v", "-count=1", "-timeout", "30m", "./tests/parallels/", "-args",
			"-look=" + fmt.Sprint(r.V("LOOK") != "0")}
		if r.On("REUSE") {
			args = append(args, "-reuse")
		}
		return r.Go(nil, args...)
	})
	add("check-omarchy", "on Omarchy: the capture kit and the Linux reference tests (sudo)", func(r *Run, _ []string) error {
		gobin, err := goPath()
		if err != nil {
			return err
		}
		return r.Cmd(nil, "sudo", "-E", "env", "PATH="+os.Getenv("PATH"), gobin, "test", "-tags", "omarchy", "-v", "-count=1", "-timeout", "15m", "./tests/omarchy/")
	})
	add("check-native-link", "this computer: GoOutside to a running native godeep (proc:/version, NPU TestANE, Tailscale darianmavgo.github; GOOUTSIDE_TARGET, else a LAN beacon)", func(r *Run, _ []string) error {
		return r.Go(nil, "test", "-tags", "gooutside", "-v", "-count=1", "-timeout", "3m", "-run", "TestNativeConnectivity", "./tests/gooutside/")
	})
	add("check-native", "after a native boot: its selftest report and driver failures (LOG=FILE)", func(r *Run, _ []string) error {
		args := []string{"test", "-tags", "native", "-v", "-count=1", "./tests/native/"}
		if l := r.V("LOG"); l != "" {
			args = append(args, "-args", "-log="+l)
		}
		return r.Go(nil, args...)
	})
	add("check-focus", "this computer: is focus's site block really in force now (real godeep.db, hosts file, system resolver)", func(r *Run, _ []string) error {
		return r.Go(nil, "test", "-tags", "focus", "-v", "-count=1", "./tests/focus/")
	})
	add("check-login", "this computer, live internet: Chromium 162 and Gomium as chromium162 sign in on practice sites; their traffic goes to ../godeep-private/captures and is compared (LOOK=only: only open the pages)", func(r *Run, _ []string) error {
		args := []string{"test", "-tags", "signin", "-v", "-count=1", "-run", "TestSignInLive", "./tools/modecheck"}
		if r.V("LOOK") == "only" {
			args = append(args, "-args", "-look")
		}
		return r.Go(nil, args...)
	})
	add("check-web", "this computer, live internet: Gomium against real sites (mavgo.com, darianhickman.com, google.com/gmail), and flag localhost listeners for review", func(r *Run, _ []string) error {
		return r.Go(nil, "test", "-tags", "web", "-v", "-count=1", "./tests/web/")
	})
}

// checkList is what `make check` prints.
func checkList() string {
	var names []string
	for n, t := range targets {
		if strings.HasPrefix(n, "check-") && t.aliasOf == "" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var b strings.Builder
	fmt.Fprintf(&b, "check lists the machine tests. Run one:\n")
	for _, n := range names {
		fmt.Fprintf(&b, "  %-20s %s\n", n, targets[n].doc)
	}
	return b.String()
}
