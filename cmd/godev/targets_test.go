package godev

import (
	"strings"
	"testing"
)

func TestTargetNames(t *testing.T) {
	if targets["boot"] != nil {
		t.Fatal("make boot was removed")
	}
	aliases := map[string]string{
		"hot":                      "parallels-hot",
		"hot-hosted":               "hosted-hot",
		"hot-gofar":                "gofar-hot",
		"native-install":           "install",
		"toolchain":                "toolchain-sync",
		"goos-godeep-goarch-arm64": "toolchain-godeep",
		"macapp":                   "hosted-run",
		"wififw":                   "firmware-wifi",
		"btfw":                     "firmware-bt",
		"adt":                      "devicetree",
		"parallelsmax":             "parallels-open",
		"linuxref":                 "omarchy-ref",
	}
	for old, canon := range aliases {
		got := targets[old]
		if got == nil || got.aliasOf != canon {
			t.Errorf("%s: aliasOf %q, want %s", old, aliasOf(got), canon)
		}
		if targets[canon] == nil || targets[canon].aliasOf != "" {
			t.Errorf("%s is not a canonical target", canon)
		}
	}
	if targets["check"] == nil || targets["check"].aliasOf != "" {
		t.Fatal("make check lists the check-* targets; it is not an alias of check-parallels")
	}
	if !strings.Contains(targets["check-parallels"].doc, "Parallels") {
		t.Fatal("check-parallels lost its description")
	}
	known := map[string]bool{}
	for _, g := range helpGroups {
		known[g.id] = true
	}
	for name, tgt := range targets {
		if tgt.aliasOf != "" {
			continue
		}
		if name == "help" {
			if tgt.group != "" {
				t.Errorf("help group %q, want none", tgt.group)
			}
			continue
		}
		if !known[tgt.group] {
			t.Errorf("%s group %q is not a help group", name, tgt.group)
		}
	}
	text := helpText()
	if !strings.Contains(text, "VAR=0 turns a flag off.") {
		t.Fatal("help should say VAR=0 turns a flag off")
	}
	for _, canon := range []string{"parallels-hot", "hosted-hot", "gofar-hot", "linux-hot", "macos-hot", "native-install", "toolchain-sync", "toolchain-godeep", "hosted-run", "firmware-wifi", "firmware-bt", "devicetree", "parallels-open", "omarchy-ref"} {
		if canon == "native-install" {
			continue // alias, printed on the install line
		}
		if !strings.Contains(text, "\n  "+canon+" ") && !strings.HasPrefix(strings.TrimPrefix(text, "\n"), "  "+canon+" ") {
			// names are padded with spaces to 26 columns, so the row starts "  name "
			if !strings.Contains(text, "\n  "+canon) {
				t.Errorf("help omits %s", canon)
			}
		}
	}
	for _, old := range []string{"hot", "hot-hosted", "hot-gofar", "macapp", "wififw", "btfw", "adt", "parallelsmax", "linuxref", "toolchain"} {
		if strings.Contains(text, "\n  "+old+" ") {
			t.Errorf("help lists alias %s as its own target", old)
		}
	}
	if !strings.Contains(text, "alias: hot") {
		t.Fatal("help should mark hot as an alias of parallels-hot")
	}
	list := checkList()
	if !strings.Contains(list, "check-parallels") || !strings.Contains(list, "check-omarchy") {
		t.Fatalf("check list:\n%s", list)
	}
	if strings.Contains(list, "booting") {
		t.Fatal("make check must not describe itself as booting the VM")
	}
	goals := canonicalizeGoals([]string{"goboot", "native-install"})
	if goals[0] != "goboot" || goals[1] != "install" {
		t.Fatalf("canonicalizeGoals = %v", goals)
	}
	r := &Run{goals: goals, vars: &Vars{args: map[string]string{}, saved: map[string]string{}}}
	if !gobootWantsInstall(r) {
		t.Fatal("make goboot native-install should install")
	}
	if got := canonicalizeGoals([]string{"hot"}); len(got) != 1 || got[0] != "parallels-hot" {
		t.Fatalf("hot goal = %v", got)
	}
	if got := canonicalizeGoals([]string{"hardware", "adt"}); got[1] != "adt" {
		t.Fatalf("hardware arguments were rewritten: %v", got)
	}
}

func aliasOf(t *target) string {
	if t == nil {
		return "<missing>"
	}
	return t.aliasOf
}
