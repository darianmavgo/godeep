// Package main builds docs/vocab: a SQLite vocabulary of OS and Go terms
// grounded in this repository. The Go slices in this directory are the
// source; schema.sql, seed.sql and vocab.sqlite are generated from them.
package main

import (
	"fmt"
	"strings"
)

const (
	domOS   = "os"
	domGo   = "go"
	domBoth = "both"

	stImpl = "implemented"
	stPart = "partial"
	stPlan = "planned"
	stNA   = "not applicable"
	stMiss = "missing"
)

// term is one vocabulary row. status is one of the godeep_status values.
// refs is a comma-separated list of repo paths (and, where useful, a doc section).
type term struct {
	term, domain, category, definition, mapping, status, refs string
	aliases                                                   []string
}

func t(name, domain, category, definition, mapping, status, refs string, aliases ...string) term {
	return term{
		term: name, domain: domain, category: category,
		definition: definition, mapping: mapping, status: status, refs: refs,
		aliases: aliases,
	}
}

type rel struct{ from, to, kind string }

func r(from, to, kind string) rel { return rel{from, to, kind} }

// pair is one row of go_os_mappings: a classic OS term and the Go
// ecosystem term that stands in for it here.
type pair struct{ os, goTerm, relation, note string }

func p(os, goTerm, relation, note string) pair { return pair{os, goTerm, relation, note} }

func allTerms() []term {
	var out []term
	out = append(out, memoryTerms()...)
	out = append(out, schedTerms()...)
	out = append(out, processTerms()...)
	out = append(out, fsTerms()...)
	out = append(out, driverTerms()...)
	out = append(out, bootTerms()...)
	out = append(out, netTerms()...)
	out = append(out, securityTerms()...)
	out = append(out, ipcTerms()...)
	out = append(out, persistTerms()...)
	out = append(out, observeTerms()...)
	out = append(out, graphicsTerms()...)
	out = append(out, goTerms()...)
	return out
}

func validate(terms []term, rels []rel, pairs []pair) error {
	var errs []string
	report := func(f string, args ...any) { errs = append(errs, fmt.Sprintf(f, args...)) }
	if len(terms) < 300 {
		report("expected at least 300 terms, got %d", len(terms))
	}
	domains := map[string]bool{domOS: true, domGo: true, domBoth: true}
	statuses := map[string]bool{stImpl: true, stPart: true, stPlan: true, stNA: true, stMiss: true}
	byName := map[string]term{}
	aliasOf := map[string]string{}
	for _, tm := range terms {
		if tm.term == "" || tm.definition == "" || tm.mapping == "" || tm.refs == "" || tm.category == "" {
			report("term %q has an empty field", tm.term)
			continue
		}
		if !domains[tm.domain] {
			report("%s: bad domain %q", tm.term, tm.domain)
		}
		if !statuses[tm.status] {
			report("%s: bad status %q", tm.term, tm.status)
		}
		key := fold(tm.term)
		if _, ok := byName[key]; ok {
			report("duplicate term %q", tm.term)
			continue
		}
		byName[key] = tm
		if prev, ok := aliasOf[key]; ok {
			report("term %q collides with alias of %q", tm.term, prev)
		}
		for _, a := range tm.aliases {
			ak := fold(a)
			if ak == key {
				report("%s: alias %q equals the term", tm.term, a)
				continue
			}
			if _, ok := byName[ak]; ok {
				report("alias %q of %s collides with a term", a, tm.term)
				continue
			}
			if prev, ok := aliasOf[ak]; ok {
				report("alias %q of %s collides with alias of %q", a, tm.term, prev)
				continue
			}
			aliasOf[ak] = tm.term
		}
	}
	kinds := map[string]bool{"replaces": true, "implements": true, "part_of": true, "contrasts": true, "requires": true, "uses": true}
	seenRel := map[string]bool{}
	for _, rl := range rels {
		if !kinds[rl.kind] {
			report("bad relation kind %q (%s -> %s)", rl.kind, rl.from, rl.to)
		}
		if _, ok := byName[fold(rl.from)]; !ok {
			report("relation from unknown term %q", rl.from)
		}
		if _, ok := byName[fold(rl.to)]; !ok {
			report("relation to unknown term %q", rl.to)
		}
		if fold(rl.from) == fold(rl.to) {
			report("relation %s to itself", rl.from)
		}
		rk := fold(rl.from) + "\x00" + fold(rl.to) + "\x00" + rl.kind
		if seenRel[rk] {
			report("duplicate relation %s %s %s", rl.from, rl.kind, rl.to)
		}
		seenRel[rk] = true
	}
	if len(pairs) < 25 {
		report("expected at least 25 go/os mappings, got %d", len(pairs))
	}
	seen := map[string]bool{}
	for _, pr := range pairs {
		if _, ok := byName[fold(pr.os)]; !ok {
			report("mapping os term %q missing", pr.os)
		}
		if _, ok := byName[fold(pr.goTerm)]; !ok {
			report("mapping go term %q missing", pr.goTerm)
		}
		if pr.relation == "" || pr.note == "" {
			report("mapping %s/%s incomplete", pr.os, pr.goTerm)
		}
		k := fold(pr.os) + "\x00" + fold(pr.goTerm)
		if seen[k] {
			report("duplicate mapping %s -> %s", pr.os, pr.goTerm)
		}
		seen[k] = true
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return nil
}

func fold(s string) string {
	// SQLite NOCASE is ASCII case-folding. Match that for uniqueness.
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
