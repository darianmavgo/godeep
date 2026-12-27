package boothealth

import (
	"reflect"
	"testing"
)

func TestParseFormatRoundTrip(t *testing.T) {
	in := Record{
		State:        StateBooting,
		Target:       "GODEEPDATA:godeep/latest/Image.gz",
		Attempts:     2,
		MaxAttempts:  3,
		LastCommit:   "bf1ca705",
		RevertedFrom: "GODEEPDATA:godeep/latest/Image.gz",
		RevertedTo:   "GODEEPDATA:godeep/lastgood/Image.gz",
		Reason:       "previous 2 boot(s) did not complete cleanly",
		Tried:        []string{"GODEEPDATA:godeep/latest/Image.gz", "GODEEPDATA:godeep/lastgood/Image.gz"},
	}
	raw := Format(in)
	got := Parse(raw)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("round-trip mismatch:\n got: %+v\nwant: %+v\nraw:\n%s", got, in, raw)
	}
}

func TestDecideFreshAndHealthy(t *testing.T) {
	target := TargetID("GODEEPDATA", "godeep/latest/Image.gz")

	// Empty / first boot.
	d := Decide(Record{}, target, 0)
	if d.Action != ActionBoot {
		t.Fatalf("first boot: got action %v, want ActionBoot", d.Action)
	}
	if d.Next.State != StateBooting || d.Next.Attempts != 1 || d.Next.MaxAttempts != DefaultMaxAttempts {
		t.Fatalf("first boot next = %+v", d.Next)
	}

	// Mark healthy, then boot again.
	h := MarkHealthy(d.Next, "abc12345")
	if h.State != StateHealthy || h.Attempts != 0 || h.LastCommit != "abc12345" {
		t.Fatalf("MarkHealthy = %+v", h)
	}
	d2 := Decide(h, target, 0)
	if d2.Action != ActionBoot || d2.Next.Attempts != 1 || d2.Next.LastCommit != "abc12345" {
		t.Fatalf("post-healthy boot = %+v", d2)
	}
}

func TestDecideCrashRetryThenRevert(t *testing.T) {
	target := TargetID("GODEEPDATA", "godeep/latest/Image.gz")

	// Boot 1 starts -> crashes before healthy.
	b1 := Decide(Record{}, target, 2)
	if b1.Action != ActionBoot || b1.Next.Attempts != 1 {
		t.Fatalf("boot 1 = %+v", b1)
	}

	// Boot 2 sees attempt 1 incomplete -> retries once (attempt 2/2).
	b2 := Decide(b1.Next, target, 2)
	if b2.Action != ActionBoot || b2.Next.Attempts != 2 {
		t.Fatalf("boot 2 = %+v", b2)
	}
	if b2.Reason == "" {
		t.Fatalf("boot 2 should report retry reason")
	}

	// Boot 3 sees attempt 2 incomplete -> reverts to fallback.
	b3 := Decide(b2.Next, target, 2)
	if b3.Action != ActionFallback {
		t.Fatalf("boot 3: got action %v, want ActionFallback", b3.Action)
	}
	if b3.Next.RevertedFrom != target {
		t.Fatalf("boot 3 RevertedFrom = %q, want %q", b3.Next.RevertedFrom, target)
	}
}

func TestFallbackEscalation(t *testing.T) {
	latest := TargetID("GODEEPDATA", "godeep/latest/Image.gz")
	lastgood := TargetID("GODEEPDATA", LastGoodImage)
	stableImg := TargetID("GODEEPDATA", StableImage)
	stableBin := TargetID("BOOTGODEEP1", StableLoader)

	cands := []Candidate{
		{ID: lastgood, Part: "GODEEPDATA", Image: LastGoodImage, Title: "lastgood"},
		{ID: stableImg, Part: "GODEEPDATA", Image: StableImage, Title: "stable-img"},
		{ID: stableBin, Part: "BOOTGODEEP1", Loader: StableLoader, Title: "stable-bin"},
	}

	// latest fails twice -> pick lastgood.
	b1 := Decide(Record{}, latest, 2)
	b2 := Decide(b1.Next, latest, 2)
	b3 := Decide(b2.Next, latest, 2)
	if b3.Action != ActionFallback {
		t.Fatalf("expected ActionFallback, got %v", b3.Action)
	}
	c1, ok := PickFallback(latest, b3.Next.Tried, cands)
	if !ok || c1.ID != lastgood {
		t.Fatalf("first fallback = %+v, ok=%v; want %s", c1, ok, lastgood)
	}
	rec1 := RecordFallback(b3.Next, latest, c1.ID, b3.Reason, false)

	// Suppose lastgood ALSO crashes before marking healthy -> next boot of latest
	// sees StateBooting on lastgood and latest is in Tried -> escalates to stableImg.
	b4 := Decide(rec1, latest, 2)
	if b4.Action != ActionFallback {
		t.Fatalf("after lastgood crash: got action %v, want ActionFallback", b4.Action)
	}
	c2, ok := PickFallback(latest, b4.Next.Tried, cands)
	if !ok || c2.ID != stableImg {
		t.Fatalf("second fallback = %+v, ok=%v; want %s", c2, ok, stableImg)
	}
	rec2 := RecordFallback(b4.Next, latest, c2.ID, b4.Reason, false)

	// Suppose stableImg ALSO crashes -> escalates to stableBin (loader switch).
	b5 := Decide(rec2, latest, 2)
	if b5.Action != ActionFallback {
		t.Fatalf("after stableImg crash: got action %v, want ActionFallback", b5.Action)
	}
	c3, ok := PickFallback(latest, b5.Next.Tried, cands)
	if !ok || c3.ID != stableBin {
		t.Fatalf("third fallback = %+v, ok=%v; want %s", c3, ok, stableBin)
	}
	rec3 := RecordFallback(b5.Next, latest, c3.ID, b5.Reason, true)
	if rec3.State != StateReverted || rec3.Attempts != 0 {
		t.Fatalf("loader switch record = %+v", rec3)
	}

	// Once stable boots cleanly, MarkHealthy clears Tried and keeps revert metadata.
	healthy := MarkHealthy(rec3, "stable01")
	if healthy.State != StateHealthy || len(healthy.Tried) != 0 || healthy.RevertedTo != stableBin {
		t.Fatalf("MarkHealthy after revert = %+v", healthy)
	}
}

func TestParseCommitInfoAndFormatMenuTitle(t *testing.T) {
	if got := ParseCommitInfo([]byte("75f592053\n")); got != "75f59205" {
		t.Fatalf("plain commit = %q, want 75f59205", got)
	}
	if got := ParseCommitInfo([]byte("built: 2026-12-27\ncommit: 4b5ba687c\n")); got != "4b5ba687" {
		t.Fatalf("info commit = %q, want 4b5ba687", got)
	}
	if got := ParseCommitInfo([]byte("rev: pushed from DarianPC at 2026-12-27\n")); got != "" {
		t.Fatalf("non-hex rev = %q, want empty", got)
	}
	if got := FormatMenuTitle("GoDeep OS (latest)", "75f59205"); got != "GoDeep OS (latest, 75f59205)" {
		t.Fatalf("FormatMenuTitle(parens) = %q", got)
	}
	if got := FormatMenuTitle("GoDeep OS (known good, 2e2fd0ca)", "2e2fd0ca"); got != "GoDeep OS (known good, 2e2fd0ca)" {
		t.Fatalf("FormatMenuTitle(already has commit) = %q", got)
	}
	if got := FormatMenuTitle("GoDeep OS", "75f59205"); got != "GoDeep OS (75f59205)" {
		t.Fatalf("FormatMenuTitle(plain) = %q", got)
	}
}
