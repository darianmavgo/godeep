package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
)

// test is one test of the suite, as its manifest lists it.
type test struct {
	URL   string `json:"url"`
	Area  string `json:"area"`
	File  string `json:"-"`             // its source, from the suite's directory
	Ref   string `json:"ref,omitempty"` // of a reftest
	Same  bool   `json:"same,omitempty"`
	Fuzzy []any  `json:"fuzzy,omitempty"`
	Long  bool   `json:"long,omitempty"`
}

// readManifest lists the tests that a browser can run alone: those with
// testharness.js and the reftests. Those that need testdriver.js, which has a
// browser's own automation press keys and grant permissions, are counted in
// left.
func readManifest(name string) (all []test, left map[string]int, err error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, nil, err
	}
	var m struct {
		Items map[string]map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, nil, err
	}
	left = map[string]int{}
	for _, kind := range []string{"testharness", "reftest"} {
		var walk func(path string, raw json.RawMessage) error
		walk = func(path string, raw json.RawMessage) error {
			if raw[0] == '{' {
				var dir map[string]json.RawMessage
				if err := json.Unmarshal(raw, &dir); err != nil {
					return err
				}
				for name, in := range dir {
					if err := walk(path+"/"+name, in); err != nil {
						return err
					}
				}
				return nil
			}
			var file []json.RawMessage
			if err := json.Unmarshal(raw, &file); err != nil {
				return err
			}
			for _, raw := range file[1:] {
				var item []json.RawMessage
				if err := json.Unmarshal(raw, &item); err != nil {
					return err
				}
				t := test{URL: path, File: path, Area: strings.Split(path, "/")[1]}
				var url *string
				if err := json.Unmarshal(item[0], &url); err != nil {
					return err
				}
				if url != nil {
					t.URL = "/" + strings.TrimPrefix(*url, "/")
				}
				if kind == "reftest" {
					var refs [][2]string
					if err := json.Unmarshal(item[1], &refs); err != nil {
						return err
					}
					if len(refs) != 1 {
						left["several references"]++
						continue
					}
					t.Ref, t.Same = refs[0][0], refs[0][1] == "=="
				}
				var extra struct {
					Timeout  string `json:"timeout"`
					Driver   bool   `json:"testdriver"`
					Fuzzy    []any  `json:"fuzzy"`
					Viewport any    `json:"viewport_size"`
					DPI      any    `json:"dpi"`
				}
				if err := json.Unmarshal(item[len(item)-1], &extra); err != nil {
					return err
				}
				switch {
				case extra.Driver:
					left["testdriver"]++
					continue
				case extra.Viewport != nil || extra.DPI != nil:
					left["another window size"]++
					continue
				}
				t.Long, t.Fuzzy = extra.Timeout == "long", extra.Fuzzy
				all = append(all, t)
			}
			return nil
		}
		for name, raw := range m.Items[kind] {
			if err := walk("/"+name, raw); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	slices.SortFunc(all, func(a, b test) int { return strings.Compare(a.URL, b.URL) })
	return all, left, nil
}

// pick takes about n of all: from each area by the square root of its size,
// but at least least of it. In an area it takes those whose addresses hash
// lowest, so that the same are taken each time and a new test moves few.
func pick(all []test, n, least int) (out []test, sizes map[string]int) {
	areas := map[string][]test{}
	for _, t := range all {
		areas[t.Area] = append(areas[t.Area], t)
	}
	sizes = map[string]int{}
	roots := 0.0
	names := make([]string, 0, len(areas))
	for a, ts := range areas {
		sizes[a] = len(ts)
		roots += math.Sqrt(float64(len(ts)))
		names = append(names, a)
	}
	sort.Strings(names)
	for _, a := range names {
		ts := areas[a]
		slices.SortFunc(ts, func(a, b test) int { return strings.Compare(hash(a.URL), hash(b.URL)) })
		out = append(out, ts[:min(len(ts), max(least, int(float64(n)*math.Sqrt(float64(len(ts)))/roots)))]...)
	}
	return out, sizes
}

func hash(s string) string { h := sha256.Sum256([]byte(s)); return string(h[:]) }
