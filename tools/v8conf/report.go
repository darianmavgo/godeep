package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
)

func report(rs []result, verbose bool) {
	type tally struct{ pass, fail, timeout, crash, skip int }
	dirs := map[string]*tally{}
	total := &tally{}
	msgs := map[string][]string{}
	quoted := regexp.MustCompile(`"[^"]*"|\d+`)
	for _, r := range rs {
		d := dirs[path.Dir(r.Test)]
		if d == nil {
			d = &tally{}
			dirs[path.Dir(r.Test)] = d
		}
		for _, t := range []*tally{d, total} {
			switch r.Status {
			case "pass":
				t.pass++
			case "fail":
				t.fail++
			case "timeout":
				t.timeout++
			case "crash":
				t.crash++
			default:
				t.skip++
			}
		}
		if r.Status == "pass" || r.Status == "skip" {
			continue
		}
		if verbose {
			fmt.Printf("%-8s %s: %s\n", r.Status, r.Test, r.Msg)
		}
		m := r.Msg
		if len(m) > 90 {
			m = m[:90]
		}
		m = r.Status + " " + quoted.ReplaceAllString(m, "_")
		msgs[m] = append(msgs[m], r.Test)
	}
	if !verbose {
		var keys []string
		for m := range msgs {
			keys = append(keys, m)
		}
		sort.Slice(keys, func(i, j int) bool {
			if len(msgs[keys[i]]) != len(msgs[keys[j]]) {
				return len(msgs[keys[i]]) > len(msgs[keys[j]])
			}
			return keys[i] < keys[j]
		})
		for i, m := range keys {
			if i == 50 {
				break
			}
			fmt.Printf("%5d  %s  e.g. %s\n", len(msgs[m]), m, msgs[m][0])
		}
	}
	var names []string
	for d := range dirs {
		names = append(names, d)
	}
	sort.Strings(names)
	line := func(n string, t *tally) {
		ran := t.pass + t.fail + t.timeout + t.crash
		fmt.Printf("%-28s pass %4d / %4d (%5.1f%%)  fail %4d  timeout %3d  crash %3d  skipped %d\n",
			n, t.pass, ran, 100*float64(t.pass)/float64(max(1, ran)), t.fail, t.timeout, t.crash, t.skip)
	}
	for _, d := range names {
		line(d, dirs[d])
	}
	line("total", total)
}

func compare(file string, now []result) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var old []result
	if err := json.Unmarshal(b, &old); err != nil {
		return err
	}
	was := map[string]string{}
	for _, r := range old {
		was[r.Test] = r.Status
	}
	fixed := 0
	for _, r := range now {
		w, ok := was[r.Test]
		if !ok || w == r.Status {
			continue
		}
		if r.Status == "pass" {
			fixed++
		} else if w == "pass" {
			fmt.Printf("REGRESSED %s: %s %s\n", r.Test, r.Status, r.Msg)
		}
	}
	fmt.Printf("%d newly passing since %s\n", fixed, file)
	return nil
}
