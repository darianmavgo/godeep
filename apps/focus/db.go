package focus

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"godeep/pkg/settings"
)

// Load reads the lists and the timer. A missing database is an empty policy.
func Load(ctx context.Context, st *settings.Store) (Policy, error) {
	var p Policy
	if st == nil {
		return p, nil
	}
	block, err := names(ctx, st, settings.FocusBlock)
	if err != nil {
		return p, err
	}
	allow, err := names(ctx, st, settings.FocusAllow)
	if err != nil {
		return p, err
	}
	p.Block, p.Allow = block, allow
	it, ok, err := st.Lookup(ctx, settings.FocusSession, SessionKey)
	if err != nil || !ok {
		return p, err
	}
	var sess Session
	if err := json.Unmarshal(it.Value, &sess); err != nil {
		return p, fmt.Errorf("focus: session: %w", err)
	}
	p.Start, p.End = sess.Start, sess.End
	p.Active = sess.Active(time.Now())
	return p, nil
}

func names(ctx context.Context, st *settings.Store, ns string) ([]string, error) {
	items, err := st.List(ctx, ns)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Key)
	}
	return out, nil
}

// AddBlock stores host on the block list. Adding is allowed during a block.
func AddBlock(ctx context.Context, st *settings.Store, host string) (string, error) {
	return add(ctx, st, settings.FocusBlock, host)
}

// AddAllow stores host on the allow list. Refused while a block is running,
// because an exception would weaken it.
func AddAllow(ctx context.Context, st *settings.Store, host string, now time.Time) (string, error) {
	p, err := Load(ctx, st)
	if err != nil {
		return "", err
	}
	if err := p.Locked(now); err != nil {
		return "", err
	}
	return add(ctx, st, settings.FocusAllow, host)
}

func add(ctx context.Context, st *settings.Store, ns, host string) (string, error) {
	c, err := Canonical(host)
	if err != nil {
		return "", err
	}
	if err := st.Put(ctx, ns, c, c); err != nil {
		return "", err
	}
	return c, nil
}

// RemoveBlock drops host from the block list. Refused while a block is running.
func RemoveBlock(ctx context.Context, st *settings.Store, host string, now time.Time) (string, error) {
	p, err := Load(ctx, st)
	if err != nil {
		return "", err
	}
	if err := p.Locked(now); err != nil {
		return "", err
	}
	return remove(ctx, st, settings.FocusBlock, host)
}

// RemoveAllow drops host from the allow list. Allowed during a block: the
// block only gets stricter.
func RemoveAllow(ctx context.Context, st *settings.Store, host string) (string, error) {
	return remove(ctx, st, settings.FocusAllow, host)
}

func remove(ctx context.Context, st *settings.Store, ns, host string) (string, error) {
	c, err := Canonical(host)
	if err != nil {
		return "", err
	}
	if err := st.Delete(ctx, ns, c); err != nil {
		return "", err
	}
	return c, nil
}

// Begin starts a block that ends at end, or extends one that is already
// running when end is later. The block list must not be empty.
func Begin(ctx context.Context, st *settings.Store, now, end time.Time) (Policy, error) {
	p, err := Load(ctx, st)
	if err != nil {
		return Policy{}, err
	}
	if len(p.Block) == 0 {
		return Policy{}, fmt.Errorf("focus: the block list is empty (focus block example.com)")
	}
	if err := p.CheckEnd(now, end); err != nil {
		return Policy{}, err
	}
	start := now.UTC()
	if p.Active {
		start = p.Start.UTC()
	}
	sess := Session{Start: start, End: end.UTC()}
	if err := st.Put(ctx, settings.FocusSession, SessionKey, sess); err != nil {
		return Policy{}, err
	}
	return Load(ctx, st)
}

// AbandonStart drops a timer that was just started and did not reach the
// whole computer. It does not check the lock: the caller is undoing its
// own Begin, not stopping a block that is already in force.
func AbandonStart(ctx context.Context, st *settings.Store) error {
	return st.Delete(ctx, settings.FocusSession, SessionKey)
}

// End drops the timer. Refused while the block is still running.
// The caller clears the hosts file after a successful End.
func End(ctx context.Context, st *settings.Store, now time.Time) error {
	p, err := Load(ctx, st)
	if err != nil {
		return err
	}
	if err := p.Locked(now); err != nil {
		return err
	}
	return st.Delete(ctx, settings.FocusSession, SessionKey)
}

// ClearExpired deletes the timer only when its stored end is still in the
// past. A block started a moment later, with a different end, is left alone.
func ClearExpired(ctx context.Context, st *settings.Store, now time.Time) error {
	it, ok, err := st.Lookup(ctx, settings.FocusSession, SessionKey)
	if err != nil || !ok {
		return err
	}
	var probe struct {
		End string `json:"end"`
	}
	if err := json.Unmarshal(it.Value, &probe); err != nil || probe.End == "" {
		return err
	}
	end, err := time.Parse(time.RFC3339Nano, probe.End)
	if err != nil {
		end, err = time.Parse(time.RFC3339, probe.End)
		if err != nil {
			return nil
		}
	}
	if now.Before(end) {
		return nil
	}
	// Only while it is still the timer just read (a compare and delete in
	// one transaction): settings scopes the timer to this target.
	return st.DeleteIf(ctx, settings.FocusSession, SessionKey, it.Value)
}
