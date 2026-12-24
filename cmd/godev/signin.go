package godev

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// signinParts are the tests of check-signin, in parts that take about as long
// and run side by side: what each runs, and what it leaves to another.
var signinParts = []struct{ run, skip string }{
	{"^TestSecurityPopup", ""},
	{"^TestSecurityFrameLeads$", ""},
	{"^TestSecurityPolicy", ""},
	{"^TestSecurity", "^TestSecurity(Popup|FrameLeads$|Policy)"},
	{"^(TestSignIn|TestPageBehind)", ""},
}

func init() {
	add("check-signin", "this computer, before an install: signing in and the web's security rules in Gomium, against local sites only (under a minute)", func(r *Run, _ []string) error {
		dir, err := os.MkdirTemp("", "check-signin")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		bin := filepath.Join(dir, "gomium.test.exe")
		start := time.Now()
		if err := r.Go(nil, "test", "-c", "-o", bin, "./apps/gomium/gomiumgio"); err != nil {
			return err
		}
		built := time.Since(start)
		out, errs := make([][]byte, len(signinParts)), make([]error, len(signinParts))
		var wg sync.WaitGroup
		for i, part := range signinParts {
			wg.Go(func() {
				args := []string{"-test.run", part.run, "-test.timeout", "3m"}
				if part.skip != "" {
					args = append(args, "-test.skip", part.skip)
				}
				c := r.cmdIn(r.Path("apps/gomium/gomiumgio"), bin, args...)
				out[i], errs[i] = c.CombinedOutput()
				if errs[i] == nil && bytes.Contains(out[i], []byte("no tests to run")) {
					errs[i] = errors.New("it has no tests")
				}
			})
		}
		wg.Wait()
		failed := 0
		for i, err := range errs {
			if err != nil {
				failed++
				fmt.Printf("%s: %v\n%s\n", signinParts[i].run, err, out[i])
			}
		}
		took := fmt.Sprintf("%d s, and %d s to build them", int((time.Since(start) - built).Seconds()), int(built.Seconds()))
		if failed > 0 {
			return fmt.Errorf("check-signin: %d of %d parts failed (%s)", failed, len(signinParts), took)
		}
		fmt.Printf("check-signin: all passed (%s). What they don't cover: docs/Testing.md, \"Signing in and security\"\n", took)
		return nil
	})
}
