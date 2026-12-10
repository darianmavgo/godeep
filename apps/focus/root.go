//go:build !godeep

package focus

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"
)

// RootMain is `godeep focus-root`: the part of a block that runs with an
// administrator's authority (rootplan.go). It is started only by
// ApplySystem's elevation (or by itself, for the end timer):
//
//	godeep focus-root apply PLAN   check and apply PLAN, write PLAN.result
//	godeep focus-root end -at T    sleep until T, then undo the block
func RootMain() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: godeep focus-root apply PLAN | end -at RFC3339")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "apply":
		if len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, "usage: godeep focus-root apply PLAN")
			os.Exit(2)
		}
		res := rootApplyFile(os.Args[2])
		b, _ := json.Marshal(res)
		if err := os.WriteFile(os.Args[2]+".result", b, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "focus-root:", err)
		}
		if res.Error != "" {
			fmt.Fprintln(os.Stderr, "focus-root:", res.Error)
			os.Exit(1)
		}
		fmt.Printf("rules=%d enabled=%v\n", res.Rules, res.Enabled)
	case "end":
		fs := flag.NewFlagSet("end", flag.ExitOnError)
		at := fs.String("at", "", "when to end the block (RFC 3339); empty: now")
		fs.Parse(os.Args[2:])
		var t time.Time
		if *at != "" {
			var err error
			if t, err = time.Parse(time.RFC3339, *at); err != nil {
				fmt.Fprintln(os.Stderr, "focus-root end:", err)
				os.Exit(2)
			}
		}
		if d := time.Until(t); d > 0 {
			time.Sleep(d)
		}
		if err := rootEnd(); err != nil {
			fmt.Fprintln(os.Stderr, "focus-root end:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintln(os.Stderr, "usage: godeep focus-root apply PLAN | end -at RFC3339")
		os.Exit(2)
	}
}

func rootApplyFile(path string) RootResult {
	b, err := os.ReadFile(path)
	if err != nil {
		return RootResult{Error: err.Error()}
	}
	var p RootPlan
	if err := json.Unmarshal(b, &p); err != nil {
		return RootResult{Error: "plan: " + err.Error()}
	}
	cur, err := os.ReadFile(hostsPath())
	if err != nil && !os.IsNotExist(err) {
		return RootResult{Error: err.Error()}
	}
	addrs, err := CheckRootPlan(p, string(cur), time.Now())
	if err != nil {
		return RootResult{Error: "refused: " + err.Error()}
	}
	res, err := rootApply(p, addrs)
	if err != nil {
		res.Error = err.Error()
	}
	return res
}

// writeHostsInPlace rewrites the hosts file keeping its owner and mode.
func writeHostsInPlace(text string) error {
	path := hostsPath()
	cur, err := os.ReadFile(path)
	if err == nil && bytes.Equal(cur, []byte(text)) {
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// restoreHosts puts the cleared text back, but only if the file still
// holds what the block wrote (someone else's later edit wins).
func restoreHosts(applied, cleared string) error {
	a, err := os.ReadFile(applied)
	if err != nil {
		return nil
	}
	c, err := os.ReadFile(cleared)
	if err != nil {
		return nil
	}
	cur, err := os.ReadFile(hostsPath())
	if err != nil || !bytes.Equal(cur, a) {
		return nil
	}
	return writeHostsInPlace(string(c))
}

var errNoFirewall = errors.New("no firewall support on this system: the hosts file and godeep's own network hold the block")
