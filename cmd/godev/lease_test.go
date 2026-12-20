package godev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLeaseAcquireStatusReleaseLifecycle(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	initial, err := ReadLeaseStatus(dir, "applem1")
	if err != nil {
		t.Fatalf("ReadLeaseStatus initial: %v", err)
	}
	if initial.Held || initial.Expired {
		t.Fatalf("expected free initial status, got %+v", initial)
	}
	list, err := ListLeases(dir)
	if err != nil {
		t.Fatalf("ListLeases initial: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected 0 initial leases, got %d", len(list))
	}

	h, err := AcquireLease(ctx, dir, LeaseOptions{
		Resource: "applem1",
		Agent:    "claude",
		Task:     "TestISP",
		TTL:      2 * time.Minute,
	})
	if err != nil {
		t.Fatalf("AcquireLease: %v", err)
	}
	if h.Path != filepath.Join(dir, "applem1.lock") {
		t.Fatalf("unexpected lock path %q", h.Path)
	}
	if h.Lease.PID != os.Getpid() {
		t.Fatalf("PID = %d, want %d", h.Lease.PID, os.Getpid())
	}

	status, err := ReadLeaseStatus(dir, "applem1")
	if err != nil {
		t.Fatalf("ReadLeaseStatus held: %v", err)
	}
	if !status.Held || status.Expired {
		t.Fatalf("expected active held status, got %+v", status)
	}
	if status.Agent != "claude" || status.Task != "TestISP" || status.Resource != "applem1" {
		t.Fatalf("unexpected metadata: %+v", status.Lease)
	}
	if status.Remaining <= 0 || status.Remaining > 2*time.Minute {
		t.Fatalf("unexpected remaining duration: %v", status.Remaining)
	}

	list, err = ListLeases(dir)
	if err != nil {
		t.Fatalf("ListLeases active: %v", err)
	}
	if len(list) != 1 || list[0].Resource != "applem1" || !list[0].Held {
		t.Fatalf("unexpected list: %+v", list)
	}

	if err := h.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	// Second Release must be idempotent.
	if err := h.Release(); err != nil {
		t.Fatalf("second Release: %v", err)
	}

	after, err := ReadLeaseStatus(dir, "applem1")
	if err != nil {
		t.Fatalf("ReadLeaseStatus after release: %v", err)
	}
	if after.Held || after.Expired {
		t.Fatalf("expected free status after release, got %+v", after)
	}

	list, err = ListLeases(dir)
	if err != nil {
		t.Fatalf("ListLeases after release: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected 0 leases after release, got %+v", list)
	}
}

func TestLeaseContentionAndMutualExclusion(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	holder, err := AcquireLease(ctx, dir, LeaseOptions{
		Resource: "applem1",
		Agent:    "claude",
		Task:     "TestISP",
		TTL:      74 * time.Second,
	})
	if err != nil {
		t.Fatalf("AcquireLease holder: %v", err)
	}

	// Second acquisition uses a distinct open file descriptor and must fail with contention info.
	_, err = AcquireLease(ctx, dir, LeaseOptions{
		Resource: "applem1",
		Agent:    "gemini",
		Task:     "TestDCP",
		TTL:      time.Minute,
	})
	if err == nil {
		t.Fatal("expected contention error, got nil")
	}
	if !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("expected ErrLeaseHeld, got %v", err)
	}
	var ce *LeaseContentionError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *LeaseContentionError, got %T: %v", err, err)
	}
	pattern := regexp.MustCompile(`^applem1 leased by claude \(TestISP, \d+s remaining\)$`)
	if !pattern.MatchString(err.Error()) {
		t.Fatalf("contention error = %q, want match %s", err.Error(), pattern)
	}
	if err := holder.Release(); err != nil {
		t.Fatalf("Release holder: %v", err)
	}

	// Concurrent goroutines racing via WaitLease must observe strict mutual exclusion.
	const workers = 8
	var active atomic.Int32
	var maxActive atomic.Int32
	var completed atomic.Int32
	var wg sync.WaitGroup
	errCh := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			lh, err := WaitLease(wctx, dir, LeaseOptions{
				Resource:     "parallels-GoDeep",
				Agent:        "worker",
				Task:         "concurrent-check",
				TTL:          time.Minute,
				PollInterval: 3 * time.Millisecond,
			})
			if err != nil {
				errCh <- err
				return
			}
			cur := active.Add(1)
			for {
				prev := maxActive.Load()
				if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(1 * time.Millisecond)
			active.Add(-1)
			if err := lh.Release(); err != nil {
				errCh <- err
				return
			}
			completed.Add(1)
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent worker error: %v", err)
	}
	if maxActive.Load() != 1 {
		t.Fatalf("mutual exclusion violated: max concurrent holders = %d, want 1", maxActive.Load())
	}
	if completed.Load() != workers {
		t.Fatalf("completed = %d, want %d", completed.Load(), workers)
	}
}

func TestWaitLeaseContextCancellation(t *testing.T) {
	dir := t.TempDir()
	holder, err := AcquireLease(context.Background(), dir, LeaseOptions{
		Resource: "applem1",
		Agent:    "claude",
		Task:     "TestISP",
		TTL:      time.Minute,
	})
	if err != nil {
		t.Fatalf("AcquireLease holder: %v", err)
	}
	defer holder.Release()

	// Deadline cancellation.
	timeoutCtx, cancelTimeout := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancelTimeout()
	start := time.Now()
	_, err = WaitLease(timeoutCtx, dir, LeaseOptions{
		Resource:     "applem1",
		Agent:        "gemini",
		Task:         "TestDCP",
		PollInterval: 5 * time.Millisecond,
	})
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("WaitLease took too long to cancel: %v", elapsed)
	}

	// Explicit cancellation.
	cancelCtx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(15 * time.Millisecond)
		cancel()
	}()
	_, err = WaitLease(cancelCtx, dir, LeaseOptions{
		Resource:     "applem1",
		Agent:        "gemini",
		Task:         "TestDCP",
		PollInterval: 5 * time.Millisecond,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestWaitLeaseAcquiresAfterRelease(t *testing.T) {
	dir := t.TempDir()
	holder, err := AcquireLease(context.Background(), dir, LeaseOptions{
		Resource: "applem1",
		Agent:    "claude",
		Task:     "TestISP",
		TTL:      time.Minute,
	})
	if err != nil {
		t.Fatalf("AcquireLease holder: %v", err)
	}

	releaseDone := make(chan error, 1)
	go func() {
		time.Sleep(25 * time.Millisecond)
		releaseDone <- holder.Release()
	}()

	waitCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	next, err := WaitLease(waitCtx, dir, LeaseOptions{
		Resource:     "applem1",
		Agent:        "gemini",
		Task:         "TestWiFi",
		TTL:          time.Minute,
		PollInterval: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("WaitLease: %v", err)
	}
	defer next.Release()

	if relErr := <-releaseDone; relErr != nil {
		t.Fatalf("holder.Release: %v", relErr)
	}
	if next.Lease.Agent != "gemini" || next.Lease.Task != "TestWiFi" {
		t.Fatalf("unexpected acquired lease: %+v", next.Lease)
	}
}

func TestLeaseWatchdogExpiration(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	// Case 1: Stale lock file on disk with no active OS flock and ExpiresAt in the past.
	stale := Lease{
		Resource:   "applem1",
		Agent:      "claude",
		Task:       "TestISP",
		PID:        999999,
		Host:       "build-host",
		AcquiredAt: time.Now().UTC().Add(-20 * time.Minute),
		ExpiresAt:  time.Now().UTC().Add(-10 * time.Minute),
	}
	raw, err := json.MarshalIndent(stale, "", "  ")
	if err != nil {
		t.Fatalf("marshal stale lease: %v", err)
	}
	stalePath := filepath.Join(dir, "applem1.lock")
	if err := os.WriteFile(stalePath, raw, 0o600); err != nil {
		t.Fatalf("write stale lock file: %v", err)
	}

	info, err := ReadLeaseStatus(dir, "applem1")
	if err != nil {
		t.Fatalf("ReadLeaseStatus stale: %v", err)
	}
	if info.Held {
		t.Fatalf("expected stale unlocked lease not to be held, got %+v", info)
	}
	if !info.Expired {
		t.Fatalf("expected stale lease to be marked expired, got %+v", info)
	}
	if info.Remaining != 0 {
		t.Fatalf("expected 0 remaining on expired lease, got %v", info.Remaining)
	}
	if info.Agent != "claude" || info.Task != "TestISP" {
		t.Fatalf("expected stale metadata preserved, got %+v", info.Lease)
	}

	listed, err := ListLeases(dir)
	if err != nil {
		t.Fatalf("ListLeases stale: %v", err)
	}
	if len(listed) != 1 || !listed[0].Expired || listed[0].Held {
		t.Fatalf("expected stale expired lease in ListLeases, got %+v", listed)
	}

	// AcquireLease must cleanly reclaim the expired stale lock.
	reclaimed, err := AcquireLease(ctx, dir, LeaseOptions{
		Resource: "applem1",
		Agent:    "gemini",
		Task:     "TestDCP",
		TTL:      time.Minute,
	})
	if err != nil {
		t.Fatalf("AcquireLease reclaim stale: %v", err)
	}
	if err := reclaimed.Release(); err != nil {
		t.Fatalf("Release reclaimed: %v", err)
	}

	// Case 2: Live lock held past a short watchdog TTL reports Expired=true while still Held=true.
	shortHold, err := AcquireLease(ctx, dir, LeaseOptions{
		Resource: "parallels-slot1",
		Agent:    "claude",
		Task:     "TestWebStack",
		TTL:      20 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("AcquireLease short TTL: %v", err)
	}
	defer shortHold.Release()

	time.Sleep(35 * time.Millisecond)

	expiredHeld, err := ReadLeaseStatus(dir, "parallels-slot1")
	if err != nil {
		t.Fatalf("ReadLeaseStatus expired held: %v", err)
	}
	if !expiredHeld.Held || !expiredHeld.Expired || expiredHeld.Remaining != 0 {
		t.Fatalf("expected held+expired status, got %+v", expiredHeld)
	}
	_, err = AcquireLease(ctx, dir, LeaseOptions{
		Resource: "parallels-slot1",
		Agent:    "gemini",
		Task:     "TestNext",
	})
	if !errors.Is(err, ErrLeaseHeld) || !strings.Contains(err.Error(), "watchdog expired") {
		t.Fatalf("expected watchdog expired contention error, got %v", err)
	}
}

func TestLeaseSanitizeAndEnvDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GODEEP_LEASE_DIR", dir)

	h, err := AcquireLease(context.Background(), "", LeaseOptions{
		Resource: "parallels/GoDeep:slot 1",
		Agent:    "gemini",
		Task:     "TestWeb",
	})
	if err != nil {
		t.Fatalf("AcquireLease with env dir: %v", err)
	}
	defer h.Release()

	wantPath := filepath.Join(dir, "parallels-GoDeep-slot-1.lock")
	if h.Path != wantPath {
		t.Fatalf("path = %q, want %q", h.Path, wantPath)
	}

	if _, err := AcquireLease(context.Background(), dir, LeaseOptions{Resource: "   "}); err == nil {
		t.Fatal("expected error for empty resource name")
	}
	if _, err := AcquireLease(context.Background(), dir, LeaseOptions{Resource: ".."}); err == nil {
		t.Fatal("expected error for invalid resource name")
	}
}

func TestLeaseCLIWorkflow(t *testing.T) {
	if targets["lease"] == nil {
		t.Fatal("godev lease target is not registered")
	}
	if !strings.Contains(helpText(), "\n  lease ") {
		t.Fatal("godev help omits lease target")
	}

	dir := t.TempDir()
	ctx := context.Background()

	var buf bytes.Buffer
	if err := runLeaseCmd(ctx, &buf, []string{"status", "--dir", dir}); err != nil {
		t.Fatalf("cli status empty: %v", err)
	}
	if !strings.Contains(buf.String(), "no active leases") {
		t.Fatalf("unexpected empty status output: %q", buf.String())
	}

	buf.Reset()
	if err := runLeaseCmd(ctx, &buf, []string{"acquire", "applem1", "--agent", "claude", "--task", "TestISP", "--ttl", "2m", "--dir", dir}); err != nil {
		t.Fatalf("cli acquire: %v", err)
	}
	if !strings.Contains(buf.String(), "acquired applem1") {
		t.Fatalf("unexpected acquire output: %q", buf.String())
	}

	buf.Reset()
	if err := runLeaseCmd(ctx, &buf, []string{"status", "applem1", "--dir", dir}); err != nil {
		t.Fatalf("cli status applem1: %v", err)
	}
	if !strings.Contains(buf.String(), "applem1 leased by claude (TestISP,") {
		t.Fatalf("unexpected status output: %q", buf.String())
	}

	// Second CLI acquire while unexpired must fail with formatted contention error.
	buf.Reset()
	err := runLeaseCmd(ctx, &buf, []string{"acquire", "applem1", "--agent", "gemini", "--dir", dir})
	if !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("expected ErrLeaseHeld on second cli acquire, got %v", err)
	}

	// Release detached CLI lease.
	buf.Reset()
	if err := runLeaseCmd(ctx, &buf, []string{"release", "applem1", "--dir", dir}); err != nil {
		t.Fatalf("cli release: %v", err)
	}
	if !strings.Contains(buf.String(), "released applem1") {
		t.Fatalf("unexpected release output: %q", buf.String())
	}

	// Verify ReleaseLease refuses to break an actively flocked in-process lease.
	live, err := AcquireLease(ctx, dir, LeaseOptions{
		Resource: "applem1",
		Agent:    "claude",
		Task:     "LiveBoot",
		TTL:      time.Minute,
	})
	if err != nil {
		t.Fatalf("AcquireLease live: %v", err)
	}
	defer live.Release()

	if err := ReleaseLease(dir, "applem1"); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("expected ReleaseLease to refuse live flocked lease, got %v", err)
	}
}
