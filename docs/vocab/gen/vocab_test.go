package main

import "testing"

func TestVocabulary(t *testing.T) {
	terms := allTerms()
	rels := allRels()
	pairs := allPairs()
	if err := validate(terms, rels, pairs); err != nil {
		t.Fatal(err)
	}
	// Every category we publish queries against must actually occur.
	need := []string{
		"memory", "scheduling", "processes", "filesystems", "drivers", "boot",
		"networking", "security", "ipc", "persistence", "observability",
		"graphics", "concurrency", "runtime", "toolchain",
	}
	have := map[string]bool{}
	for _, tm := range terms {
		have[tm.category] = true
	}
	for _, c := range need {
		if !have[c] {
			t.Errorf("no terms in category %s", c)
		}
	}
}
