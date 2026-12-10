//go:build !godeep

package focus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"godeep/pkg/settings"
)

var errCancelled = errors.New("not applied to the rest of the computer: the administrator prompt was cancelled")

// AppliedKey is focus.session's record of the block godeep last applied to
// the whole computer: its end and the boot it was applied on (pf forgets
// its rules at a restart). The firewall half is root's, so this record is
// how godeep knows it holds.
const AppliedKey = "applied"

type appliedStamp struct {
	EndsAt string `json:"ends_at"` // RFC 3339; "" when the last apply ended a block
	Boot   string `json:"boot"`
}

// Applied is what ApplySystem did, for a line to the person.
type Applied struct {
	Names, Addrs, Rules int
	Enabled             bool
	Exempt              []string
	Ended               bool
	Note                string
}

// Line is the result in words.
func (a Applied) Line() string {
	if a.Ended {
		return "Block ended for the whole computer: every site opens again"
	}
	s := fmt.Sprintf("Blocked in every app: %d names in the hosts file, %d addresses in the firewall (%d rules)", a.Names, a.Addrs, a.Rules)
	if len(a.Exempt) > 0 {
		s += " · " + strings.Join(a.Exempt, ", ") + " only in the hosts file (shares Google's servers)"
	}
	if a.Note != "" {
		s += " · " + a.Note
	}
	return s
}

// ApplySystem makes the whole computer match the policy in st: the
// hosts file and the firewall, as an administrator (one prompt), with a
// root timer that undoes both when the block ends. Starting or changing
// a block calls it (ApplyIfNeeded); there is no separate apply step.
func ApplySystem(ctx context.Context, st *settings.Store) (Applied, error) {
	p, err := Load(ctx, st)
	if err != nil {
		return Applied{}, err
	}
	now := time.Now()
	active := p.Active && now.Before(p.End)
	if !active {
		p.Active = false
	}
	hf, err := PlanHostsStore(ctx, st, p)
	if err != nil {
		return Applied{}, err
	}
	addrs, exempt := PlanFirewall(ctx, p)
	plan := RootPlan{Cleared: hf.Cleared, Addrs: addrs}
	if !hf.InSync {
		plan.Hosts = &hf.Want
	}
	if active {
		plan.EndsAt = p.End
	}
	cur, _ := os.ReadFile(hostsPath())
	if _, err := CheckRootPlan(plan, string(cur), now); err != nil {
		return Applied{}, err // the elevated side would refuse it too
	}
	exe, err := os.Executable()
	if err != nil {
		return Applied{}, err
	}
	dir, err := os.MkdirTemp("", "godeep-focus-")
	if err != nil {
		return Applied{}, err
	}
	defer os.RemoveAll(dir)
	os.Chmod(dir, 0o700)
	planPath := filepath.Join(dir, "plan.json")
	b, _ := json.Marshal(plan)
	if err := os.WriteFile(planPath, b, 0o600); err != nil {
		return Applied{}, err
	}
	eerr := elevate(ctx, exe, planPath, reason(hf.Names, len(addrs), active))
	rb, err := os.ReadFile(planPath + ".result")
	if eerr != nil && (err != nil || errors.Is(eerr, errCancelled)) {
		return Applied{}, eerr
	}
	if err != nil {
		return Applied{}, errors.New("the administrator step left no result")
	}
	var res RootResult
	if err := json.Unmarshal(rb, &res); err != nil {
		return Applied{}, err
	}
	if res.Error != "" {
		return Applied{}, errors.New(res.Error)
	}
	if active && len(addrs) > 0 && (res.Rules == 0 || !res.Enabled) && res.Note == "" {
		return Applied{}, fmt.Errorf("the firewall didn't take the rules (rules=%d enabled=%v)", res.Rules, res.Enabled)
	}
	stamp := appliedStamp{Boot: hostBoot()}
	if active {
		stamp.EndsAt = p.End.UTC().Format(time.RFC3339)
	}
	if err := st.Put(ctx, settings.FocusSession, AppliedKey, stamp); err != nil {
		return Applied{}, err
	}
	return Applied{Names: len(hf.Names), Addrs: len(addrs), Rules: res.Rules, Enabled: res.Enabled, Exempt: exempt, Ended: !active, Note: res.Note}, nil
}

// ApplyIfNeeded makes the whole computer match st when this database's
// block requires it. A running block that the hosts file or the firewall
// does not yet match is applied. A block this database applied, and then
// ended, is taken back down. A database that is not blocking and never
// applied one does nothing, so editing a list before a block starts does
// not prompt, and neither does another database on the same computer.
func ApplyIfNeeded(ctx context.Context, st *settings.Store) (string, error) {
	p, err := Load(ctx, st)
	if err != nil {
		return "", err
	}
	if !shouldApply(ctx, st, p, time.Now()) {
		return "", nil
	}
	a, err := ApplySystem(ctx, st)
	if err != nil {
		return "", err
	}
	return a.Line(), nil
}

// shouldApply reports whether ApplySystem has work that belongs to st.
func shouldApply(ctx context.Context, st *settings.Store, p Policy, now time.Time) bool {
	active := p.Active && now.Before(p.End)
	if active {
		return !SystemInSync(ctx, st, p, now)
	}
	var s appliedStamp
	ok, _ := st.Get(ctx, settings.FocusSession, AppliedKey, &s)
	if !ok || s.Boot != hostBoot() || s.EndsAt == "" {
		return false
	}
	if hf, err := PlanHostsStore(ctx, st, p); err == nil && !hf.InSync {
		return true
	}
	end, err := time.Parse(time.RFC3339, s.EndsAt)
	return err == nil && end.After(now)
}

// SystemInSync reports whether the rest of the computer matches the
// policy: the hosts file (readable by anyone) and the record of what
// ApplySystem last did (the firewall itself is root's to read).
func SystemInSync(ctx context.Context, st *settings.Store, p Policy, now time.Time) bool {
	active := p.Active && now.Before(p.End)
	if !active {
		p.Active = false
	}
	if hf, err := PlanHostsStore(ctx, st, p); err == nil && !hf.InSync {
		return false
	}
	var s appliedStamp
	ok, _ := st.Get(ctx, settings.FocusSession, AppliedKey, &s)
	if active {
		return ok && s.EndsAt == p.End.UTC().Format(time.RFC3339) && s.Boot == hostBoot()
	}
	// Ended: in sync unless a block we applied would still be in force.
	if !ok || s.EndsAt == "" || s.Boot != hostBoot() {
		return true
	}
	end, err := time.Parse(time.RFC3339, s.EndsAt)
	return err != nil || !end.After(now)
}

// reason is the administrator prompt's line (macOS shows it).
func reason(names []string, addrs int, blocking bool) string {
	if !blocking {
		return "GoDeep wants to end its focus block, so every site opens again in every app."
	}
	var sites []string
	for _, n := range names {
		if !strings.HasPrefix(n, "www.") {
			sites = append(sites, n)
		}
	}
	shown := sites
	more := ""
	if len(sites) > 4 {
		shown, more = sites[:4], fmt.Sprintf(" and %d more", len(sites)-4)
	}
	return fmt.Sprintf("GoDeep wants to block %s%s in every app until the focus block ends (the hosts file and the firewall: %d addresses).", strings.Join(shown, ", "), more, addrs)
}
