// Package boothealth implements GoBoot's crash-detection and auto-revert
// state machine.
//
// Before jumping to a GoDeep kernel, GoBoot records StateBooting in
// GODEEPDATA:/godeep/boot_health. Once GoDeep finishes booting cleanly,
// boothealthd marks the record StateHealthy (and snapshots a known-good
// copy of latest to GODEEPDATA:/godeep/lastgood/Image.gz).
//
// If the kernel crashes, panics, or hangs (reset by GoBoot's armed hardware
// watchdog) before marking itself healthy, GoBoot sees StateBooting on the
// next boot. After MaxAttempts failed boots — or immediately if loading or
// decompressing the target kernel fails — GoBoot reverts to a stable
// fallback (lastgood/Image.gz, stable/Image.gz, BOOTGODEEP1:/godeep/stable.bin,
// or the opposite A/B slot).
package boothealth

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// RelPath is the boot health state file relative to GODEEPDATA root.
	RelPath = "godeep/boot_health"

	// LastGoodImage and LastGoodCommit store the most recently confirmed
	// healthy GoDeep kernel on GODEEPDATA.
	LastGoodImage  = "godeep/lastgood/Image.gz"
	LastGoodCommit = "godeep/lastgood/commit"

	// KnownGoodImage is the manually-blessed known-good kernel on GODEEPDATA.
	KnownGoodImage = "godeep/known-good/Image.gz"

	// LatestCommit stores the commit ID of GODEEPDATA:/godeep/latest/Image.gz.
	LatestCommit = "godeep/latest/commit"

	// StableImage is an optional explicit stable kernel Image.gz on GODEEPDATA.
	StableImage = "godeep/stable/Image.gz"

	// StableLoader and ActiveLoader are paths relative to BOOTGODEEP1 root.
	StableLoader = "godeep/stable.bin"
	ActiveLoader = "m1n1/boot.bin"

	// DefaultMaxAttempts is the number of consecutive incomplete boots of the
	// same target before GoBoot automatically reverts to a stable fallback.
	DefaultMaxAttempts = 2

	// BootWatchdogSeconds is how long GoBoot arms the hardware watchdog before
	// jumping to a GoDeep kernel so an early hang or crash resets the Mac back
	// into GoBoot. GoDeep's own watchdog driver takes over within ~5 seconds.
	BootWatchdogSeconds = 60
)

// State is the lifecycle state stored in boot_health.
type State string

const (
	StateNone     State = ""
	StateBooting  State = "booting"
	StateHealthy  State = "healthy"
	StateReverted State = "reverted"
)

// Record is the persisted contents of GODEEPDATA:/godeep/boot_health.
type Record struct {
	State        State
	Target       string   // e.g. "GODEEPDATA:godeep/latest/Image.gz"
	Attempts     int      // consecutive incomplete boots of Target
	MaxAttempts  int      // threshold before reverting (default DefaultMaxAttempts)
	LastCommit   string   // last confirmed healthy GoDeep commit
	RevertedFrom string   // failing target that triggered the most recent revert
	RevertedTo   string   // fallback target chosen on revert
	Reason       string   // human-readable revert reason
	Tried        []string // targets already attempted in the current crash sequence
}

// Action is GoBoot's decision for the upcoming boot.
type Action int

const (
	// ActionBoot proceeds with the requested target.
	ActionBoot Action = iota
	// ActionFallback reverts to a stable fallback instead of booting Target.
	ActionFallback
)

// Decision is the result of evaluating Record before booting a target.
type Decision struct {
	Action Action
	Next   Record
	Reason string
}

// Candidate describes one fallback boot option in priority order.
type Candidate struct {
	ID     string // canonical target ID, e.g. "GODEEPDATA:godeep/lastgood/Image.gz" or "BOOTGODEEP1:godeep/stable.bin"
	Part   string // partition label or UUID
	Image  string // kernel Image.gz path (empty if Loader is set)
	Loader string // stage-2 boot.bin path on Part (empty if Image is set)
	Title  string // human-readable label for logs
}

// TargetID formats a canonical partition:path identifier.
func TargetID(part, relPath string) string {
	part = strings.TrimSpace(part)
	relPath = strings.TrimPrefix(strings.TrimSpace(relPath), "/")
	if part == "" {
		return relPath
	}
	return part + ":" + relPath
}

// Parse decodes a key=value boot_health file. Unknown keys and comments are ignored.
func Parse(b []byte) Record {
	var r Record
	for _, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "state":
			switch State(strings.ToLower(v)) {
			case StateBooting, StateHealthy, StateReverted:
				r.State = State(strings.ToLower(v))
			}
		case "target":
			r.Target = v
		case "attempts":
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				r.Attempts = n
			}
		case "max_attempts":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				r.MaxAttempts = n
			}
		case "last_commit":
			r.LastCommit = v
		case "reverted_from":
			r.RevertedFrom = v
		case "reverted_to":
			r.RevertedTo = v
		case "reason":
			r.Reason = v
		case "tried":
			if v != "" {
				for _, item := range strings.Split(v, ",") {
					item = strings.TrimSpace(item)
					if item != "" {
						r.Tried = append(r.Tried, item)
					}
				}
			}
		}
	}
	return r
}

// Format serializes r into the line-oriented boot_health format.
func Format(r Record) []byte {
	var b strings.Builder
	if r.State != "" {
		fmt.Fprintf(&b, "state=%s\n", r.State)
	}
	if r.Target != "" {
		fmt.Fprintf(&b, "target=%s\n", r.Target)
	}
	fmt.Fprintf(&b, "attempts=%d\n", r.Attempts)
	maxA := r.MaxAttempts
	if maxA <= 0 {
		maxA = DefaultMaxAttempts
	}
	fmt.Fprintf(&b, "max_attempts=%d\n", maxA)
	if r.LastCommit != "" {
		fmt.Fprintf(&b, "last_commit=%s\n", r.LastCommit)
	}
	if r.RevertedFrom != "" {
		fmt.Fprintf(&b, "reverted_from=%s\n", r.RevertedFrom)
	}
	if r.RevertedTo != "" {
		fmt.Fprintf(&b, "reverted_to=%s\n", r.RevertedTo)
	}
	if r.Reason != "" {
		fmt.Fprintf(&b, "reason=%s\n", strings.ReplaceAll(r.Reason, "\n", " "))
	}
	if len(r.Tried) > 0 {
		fmt.Fprintf(&b, "tried=%s\n", strings.Join(r.Tried, ","))
	}
	return []byte(b.String())
}

// Decide evaluates prev before booting target and returns whether GoBoot
// should boot target or revert to a stable fallback.
func Decide(prev Record, target string, maxAttempts int) Decision {
	if maxAttempts <= 0 {
		maxAttempts = prev.MaxAttempts
	}
	if maxAttempts <= 0 {
		maxAttempts = DefaultMaxAttempts
	}

	if prev.State == StateBooting {
		sameTarget := strings.EqualFold(prev.Target, target)
		alreadyTried := containsFold(prev.Tried, target)

		if alreadyTried && !sameTarget {
			// A previous fallback also crashed while booting; keep escalating
			// down the fallback chain instead of retrying the original failing target.
			reason := fmt.Sprintf("previous boot of fallback %s did not complete cleanly", prev.Target)
			next := prev
			next.MaxAttempts = maxAttempts
			next.Tried = appendUniqueFold(append([]string(nil), prev.Tried...), prev.Target)
			next.Tried = appendUniqueFold(next.Tried, target)
			next.Reason = reason
			return Decision{Action: ActionFallback, Next: next, Reason: reason}
		}

		if sameTarget {
			if prev.Attempts >= maxAttempts {
				reason := fmt.Sprintf("previous %d boot(s) of %s did not complete cleanly", prev.Attempts, target)
				next := prev
				next.MaxAttempts = maxAttempts
				next.RevertedFrom = target
				next.Reason = reason
				next.Tried = appendUniqueFold(append([]string(nil), prev.Tried...), target)
				return Decision{Action: ActionFallback, Next: next, Reason: reason}
			}
			attempts := prev.Attempts + 1
			next := prev
			next.State = StateBooting
			next.Target = target
			next.Attempts = attempts
			next.MaxAttempts = maxAttempts
			reason := fmt.Sprintf("previous boot of %s did not complete cleanly (attempt %d/%d)", target, attempts, maxAttempts)
			return Decision{Action: ActionBoot, Next: next, Reason: reason}
		}
	}

	// Fresh boot (first boot, previous boot was healthy/reverted, or user switched target).
	next := Record{
		State:        StateBooting,
		Target:       target,
		Attempts:     1,
		MaxAttempts:  maxAttempts,
		LastCommit:   prev.LastCommit,
		RevertedFrom: prev.RevertedFrom,
		RevertedTo:   prev.RevertedTo,
		Reason:       prev.Reason,
	}
	return Decision{Action: ActionBoot, Next: next}
}

// RecordFallback returns the Record to persist right before switching to or
// directly booting a fallback candidate.
//
// When loaderSwitch is true (m1n1/boot.bin was overwritten with stable.bin and
// GoBoot is about to reboot), State is set to StateReverted.
// When loaderSwitch is false (GoBoot is about to jump directly to a fallback
// Image.gz), State is set to StateBooting with Attempts == MaxAttempts so that
// if the fallback itself crashes, the next boot immediately escalates to the
// next fallback in the chain.
func RecordFallback(prev Record, failingTarget, fallbackID, reason string, loaderSwitch bool) Record {
	maxA := prev.MaxAttempts
	if maxA <= 0 {
		maxA = DefaultMaxAttempts
	}
	tried := append([]string(nil), prev.Tried...)
	if failingTarget != "" {
		tried = appendUniqueFold(tried, failingTarget)
	}
	if fallbackID != "" {
		tried = appendUniqueFold(tried, fallbackID)
	}
	r := Record{
		Target:       fallbackID,
		MaxAttempts:  maxA,
		LastCommit:   prev.LastCommit,
		RevertedFrom: failingTarget,
		RevertedTo:   fallbackID,
		Reason:       reason,
		Tried:        tried,
	}
	if loaderSwitch {
		r.State = StateReverted
		r.Attempts = 0
	} else {
		r.State = StateBooting
		r.Attempts = maxA
	}
	return r
}

// MarkHealthy transitions prev to StateHealthy once GoDeep has booted cleanly.
// RevertedFrom/RevertedTo/Reason are preserved for diagnostic visibility.
func MarkHealthy(prev Record, commit string) Record {
	maxA := prev.MaxAttempts
	if maxA <= 0 {
		maxA = DefaultMaxAttempts
	}
	r := prev
	r.State = StateHealthy
	r.Attempts = 0
	r.MaxAttempts = maxA
	r.Tried = nil
	if commit != "" {
		r.LastCommit = commit
	}
	return r
}

// PickFallback selects the first candidate not matching failingTarget and not
// already present in tried.
func PickFallback(failingTarget string, tried []string, candidates []Candidate) (Candidate, bool) {
	for _, c := range candidates {
		if c.ID == "" {
			continue
		}
		if failingTarget != "" && strings.EqualFold(c.ID, failingTarget) {
			continue
		}
		if containsFold(tried, c.ID) {
			continue
		}
		return c, true
	}
	return Candidate{}, false
}

func containsFold(list []string, target string) bool {
	for _, s := range list {
		if strings.EqualFold(s, target) {
			return true
		}
	}
	return false
}

func appendUniqueFold(list []string, item string) []string {
	if item == "" || containsFold(list, item) {
		return list
	}
	return append(list, item)
}

// ParseCommitInfo extracts a short git commit hash (7–12 hex chars) from a
// plain commit file or an info.txt file ("commit: <hash>" or "rev: <hash>").
func ParseCommitInfo(b []byte) string {
	for _, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			k = strings.ToLower(strings.TrimSpace(k))
			v = strings.TrimSpace(v)
			if k == "commit" || k == "rev" {
				if h := firstHexCommit(v); h != "" {
					return h
				}
			}
			continue
		}
		if h := firstHexCommit(line); h != "" {
			return h
		}
	}
	return ""
}

func firstHexCommit(s string) string {
	for _, w := range strings.Fields(s) {
		w = strings.Trim(w, ",();[]")
		if len(w) < 7 || len(w) > 40 {
			continue
		}
		hex := true
		for i := 0; i < len(w); i++ {
			c := w[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				hex = false
				break
			}
		}
		if hex {
			if len(w) > 8 {
				w = w[:8]
			}
			return strings.ToLower(w)
		}
	}
	return ""
}

// FormatMenuTitle annotates a GoBoot menu entry title with commit if not
// already present: "GoDeep OS (latest)" + "75f59205" -> "GoDeep OS (latest, 75f59205)".
func FormatMenuTitle(title, commit string) string {
	commit = strings.TrimSpace(commit)
	if commit == "" || strings.Contains(strings.ToLower(title), strings.ToLower(commit)) {
		return title
	}
	if strings.HasSuffix(title, ")") {
		return title[:len(title)-1] + ", " + commit + ")"
	}
	return title + " (" + commit + ")"
}
