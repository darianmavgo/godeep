package godev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Hardware & VM resource lease locks (docs/04-multi-agent-testing-workflow.md §4.2).
//
// Each shared resource (e.g. "applem1", "parallels-GoDeep") maps to a lock
// file at <leaseDir>/<sanitized-resource>.lock containing JSON metadata about
// the current holder and watchdog expiration timestamp. On Unix hosts the file
// is protected by a real advisory OS flock(2); on non-Unix hosts it falls back
// to atomic exclusive lock files with TTL-based stale reclamation.

const (
	// DefaultLeaseTTL is the watchdog timeout when LeaseOptions.TTL is zero.
	DefaultLeaseTTL      = 10 * time.Minute
	defaultLeasePollWait = 50 * time.Millisecond
)

// ErrLeaseHeld is wrapped by LeaseContentionError so callers can check
// errors.Is(err, ErrLeaseHeld).
var ErrLeaseHeld = errors.New("lease held")

// Lease is the JSON metadata persisted inside <leaseDir>/<resource>.lock.
type Lease struct {
	Resource   string    `json:"resource"`
	Agent      string    `json:"agent"`
	Task       string    `json:"task,omitempty"`
	PID        int       `json:"pid"`
	Host       string    `json:"host,omitempty"`
	AcquiredAt time.Time `json:"acquired_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// LeaseOptions configures AcquireLease and WaitLease.
type LeaseOptions struct {
	Resource     string
	Agent        string
	Task         string
	TTL          time.Duration // defaults to DefaultLeaseTTL (10m)
	PollInterval time.Duration // WaitLease retry interval; defaults to 50ms
	LeaseDir     string        // optional directory override when dir arg is empty
}

// LeaseInfo describes the inspected state of a resource lock file.
type LeaseInfo struct {
	Lease
	Path      string        `json:"path"`
	Held      bool          `json:"held"`
	Expired   bool          `json:"expired"`
	Remaining time.Duration `json:"remaining"`
}

// String renders a single-line human-readable status summary.
func (info LeaseInfo) String() string {
	res := info.Resource
	if res == "" {
		res = "resource"
	}
	if info.Held {
		return formatHeldLease(info)
	}
	if info.Expired {
		agent := info.Agent
		if agent == "" {
			agent = "unknown"
		}
		if info.Task != "" {
			return fmt.Sprintf("%s expired (was %s, %s, pid %d)", res, agent, info.Task, info.PID)
		}
		return fmt.Sprintf("%s expired (was %s, pid %d)", res, agent, info.PID)
	}
	return fmt.Sprintf("%s: free", res)
}

// LeaseContentionError reports that a resource is already leased by another holder.
type LeaseContentionError struct {
	Info LeaseInfo
}

func (e *LeaseContentionError) Error() string {
	return formatHeldLease(e.Info)
}

func (e *LeaseContentionError) Unwrap() error {
	return ErrLeaseHeld
}

func formatHeldLease(info LeaseInfo) string {
	res := info.Resource
	if res == "" {
		res = "resource"
	}
	agent := info.Agent
	if agent == "" {
		agent = "unknown"
	}
	var details []string
	if info.Task != "" {
		details = append(details, info.Task)
	}
	if !info.ExpiresAt.IsZero() {
		if info.Expired || info.Remaining <= 0 {
			details = append(details, "watchdog expired")
		} else {
			secs := int(math.Ceil(info.Remaining.Seconds()))
			if secs < 1 {
				secs = 1
			}
			details = append(details, fmt.Sprintf("%ds remaining", secs))
		}
	}
	if len(details) == 0 {
		return fmt.Sprintf("%s leased by %s", res, agent)
	}
	return fmt.Sprintf("%s leased by %s (%s)", res, agent, strings.Join(details, ", "))
}

// LeaseHandle owns an acquired lease lock until Release or Detach is called.
type LeaseHandle struct {
	Lease Lease
	Path  string

	mu       sync.Mutex
	file     *os.File
	released bool
}

// Release clears the lease metadata and releases the underlying OS lock.
// Calling Release more than once is a safe no-op.
func (h *LeaseHandle) Release() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return nil
	}
	h.released = true
	f := h.file
	h.file = nil
	if f == nil {
		return nil
	}
	return unlockLeaseFile(f, h.Path, true)
}

// Detach closes the underlying OS lock handle while keeping the lease metadata
// on disk until ReleaseLease is called or the watchdog TTL expires.
func (h *LeaseHandle) Detach() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return nil
	}
	h.released = true
	f := h.file
	h.file = nil
	if f == nil {
		return nil
	}
	return unlockLeaseFile(f, h.Path, false)
}

// DefaultLeaseDir resolves the lease directory from dir, GODEEP_LEASE_DIR,
// or filepath.Join(os.TempDir(), "godeep", "leases").
func DefaultLeaseDir(dir string) string {
	return resolveLeaseDir(dir, "")
}

func resolveLeaseDir(dir, optDir string) string {
	if d := strings.TrimSpace(dir); d != "" {
		return d
	}
	if d := strings.TrimSpace(optDir); d != "" {
		return d
	}
	if d := strings.TrimSpace(os.Getenv("GODEEP_LEASE_DIR")); d != "" {
		return d
	}
	return filepath.Join(os.TempDir(), "godeep", "leases")
}

func defaultLeaseAgent() string {
	for _, key := range []string{"GODEV_AGENT", "GODEEP_AGENT", "USER", "USERNAME"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return "unknown"
}

func sanitizeLeaseResource(resource string) (string, error) {
	raw := strings.TrimSpace(resource)
	if raw == "" {
		return "", errors.New("lease resource name is empty")
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	clean := strings.TrimLeft(b.String(), ".")
	clean = strings.ReplaceAll(clean, "..", "-")
	if clean == "" || strings.Trim(clean, "-_.") == "" {
		return "", fmt.Errorf("invalid lease resource name %q", resource)
	}
	return clean, nil
}

// AcquireLease attempts a single non-blocking acquisition of the named resource.
// If another holder currently owns the lease, it returns a *LeaseContentionError
// wrapping ErrLeaseHeld.
func AcquireLease(ctx context.Context, dir string, opts LeaseOptions) (*LeaseHandle, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sanitized, err := sanitizeLeaseResource(opts.Resource)
	if err != nil {
		return nil, err
	}
	leaseDir := resolveLeaseDir(dir, opts.LeaseDir)
	if err := os.MkdirAll(leaseDir, 0o700); err != nil {
		return nil, fmt.Errorf("create lease dir %s: %w", leaseDir, err)
	}
	lockPath := filepath.Join(leaseDir, sanitized+".lock")

	ttl := opts.TTL
	if ttl <= 0 {
		ttl = DefaultLeaseTTL
	}
	agent := strings.TrimSpace(opts.Agent)
	if agent == "" {
		agent = defaultLeaseAgent()
	}
	host, _ := os.Hostname()
	resourceName := strings.TrimSpace(opts.Resource)
	taskName := strings.TrimSpace(opts.Task)

	const maxBusyRetries = 10
	for attempt := 0; attempt < maxBusyRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, locked, err := tryLockLeaseFile(lockPath)
		if err != nil {
			return nil, fmt.Errorf("lock %s: %w", lockPath, err)
		}
		if locked {
			existing, hasMeta, readErr := readLeaseFromFile(f)
			now := time.Now().UTC()
			if readErr == nil && hasMeta && !existing.ExpiresAt.IsZero() && now.Before(existing.ExpiresAt) {
				_ = unlockLeaseFile(f, lockPath, false)
				info := makeLeaseInfo(existing, lockPath, true, now)
				if info.Resource == "" {
					info.Resource = resourceName
				}
				return nil, &LeaseContentionError{Info: info}
			}
			lease := Lease{
				Resource:   resourceName,
				Agent:      agent,
				Task:       taskName,
				PID:        os.Getpid(),
				Host:       host,
				AcquiredAt: now,
				ExpiresAt:  now.Add(ttl),
			}
			if err := writeLeaseToFile(f, lease); err != nil {
				_ = unlockLeaseFile(f, lockPath, true)
				return nil, fmt.Errorf("write lease %s: %w", lockPath, err)
			}
			return &LeaseHandle{
				Lease: lease,
				Path:  lockPath,
				file:  f,
			}, nil
		}

		// Lock is currently held by another open file description or process.
		existing, hasMeta, readErr := readLeaseFromPath(lockPath)
		if readErr == nil && hasMeta {
			info := makeLeaseInfo(existing, lockPath, true, time.Now().UTC())
			if info.Resource == "" {
				info.Resource = resourceName
			}
			return nil, &LeaseContentionError{Info: info}
		}
		if attempt+1 < maxBusyRetries {
			timer := time.NewTimer(5 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
	}

	info := LeaseInfo{
		Lease: Lease{Resource: resourceName},
		Path:  lockPath,
		Held:  true,
	}
	return nil, &LeaseContentionError{Info: info}
}

// WaitLease polls AcquireLease until the resource is acquired or ctx is canceled.
func WaitLease(ctx context.Context, dir string, opts LeaseOptions) (*LeaseHandle, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = defaultLeasePollWait
	}
	for {
		h, err := AcquireLease(ctx, dir, opts)
		if err == nil {
			return h, nil
		}
		if !errors.Is(err, ErrLeaseHeld) {
			return nil, err
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// ReadLeaseStatus inspects the current state of a single resource lease.
func ReadLeaseStatus(dir, resource string) (*LeaseInfo, error) {
	sanitized, err := sanitizeLeaseResource(resource)
	if err != nil {
		return nil, err
	}
	leaseDir := resolveLeaseDir(dir, "")
	lockPath := filepath.Join(leaseDir, sanitized+".lock")
	return readLeaseStatusPath(lockPath, strings.TrimSpace(resource))
}

func readLeaseStatusPath(lockPath, fallbackResource string) (*LeaseInfo, error) {
	flockHeld, exists, err := probeLeaseLock(lockPath)
	if err != nil {
		return nil, err
	}
	if !exists {
		return &LeaseInfo{
			Lease: Lease{Resource: fallbackResource},
			Path:  lockPath,
			Held:  false,
		}, nil
	}

	var existing Lease
	var hasMeta bool
	var readErr error
	attempts := 1
	if flockHeld {
		attempts = 5
	}
	for i := 0; i < attempts; i++ {
		existing, hasMeta, readErr = readLeaseFromPath(lockPath)
		if readErr == nil && hasMeta {
			break
		}
		if !flockHeld {
			break
		}
		if i+1 < attempts {
			time.Sleep(5 * time.Millisecond)
		}
	}

	if !flockHeld && !hasMeta && readErr == nil {
		return &LeaseInfo{
			Lease: Lease{Resource: fallbackResource},
			Path:  lockPath,
			Held:  false,
		}, nil
	}
	if readErr != nil {
		if flockHeld {
			return &LeaseInfo{
				Lease: Lease{Resource: fallbackResource},
				Path:  lockPath,
				Held:  true,
			}, nil
		}
		return nil, fmt.Errorf("read lease %s: %w", lockPath, readErr)
	}

	now := time.Now().UTC()
	expired := !existing.ExpiresAt.IsZero() && !now.Before(existing.ExpiresAt)
	held := flockHeld || (hasMeta && !expired)
	info := makeLeaseInfo(existing, lockPath, held, now)
	if info.Resource == "" {
		info.Resource = fallbackResource
	}
	return &info, nil
}

// ListLeases returns all active or watchdog-expired leases in dir, sorted by resource.
func ListLeases(dir string) ([]LeaseInfo, error) {
	leaseDir := resolveLeaseDir(dir, "")
	entries, err := os.ReadDir(leaseDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []LeaseInfo
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".lock") {
			continue
		}
		lockPath := filepath.Join(leaseDir, entry.Name())
		fallback := strings.TrimSuffix(entry.Name(), ".lock")
		info, err := readLeaseStatusPath(lockPath, fallback)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		if info.Held || info.Expired {
			out = append(out, *info)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Resource != out[j].Resource {
			return out[i].Resource < out[j].Resource
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// ReleaseLease releases a detached or expired lease file by resource name.
// If another live process currently holds an active OS lock on the resource,
// ReleaseLease returns a *LeaseContentionError instead of breaking its lock.
func ReleaseLease(dir, resource string) error {
	sanitized, err := sanitizeLeaseResource(resource)
	if err != nil {
		return err
	}
	leaseDir := resolveLeaseDir(dir, "")
	lockPath := filepath.Join(leaseDir, sanitized+".lock")
	released, err := releaseLeaseFile(lockPath)
	if err != nil {
		return err
	}
	if !released {
		info, statusErr := readLeaseStatusPath(lockPath, strings.TrimSpace(resource))
		if statusErr == nil && info != nil {
			info.Held = true
			return &LeaseContentionError{Info: *info}
		}
		return &LeaseContentionError{Info: LeaseInfo{
			Lease: Lease{Resource: strings.TrimSpace(resource)},
			Path:  lockPath,
			Held:  true,
		}}
	}
	return nil
}

func makeLeaseInfo(l Lease, path string, held bool, now time.Time) LeaseInfo {
	var expired bool
	var remaining time.Duration
	if !l.ExpiresAt.IsZero() {
		rem := l.ExpiresAt.Sub(now)
		if rem <= 0 {
			expired = true
			remaining = 0
		} else {
			remaining = rem
		}
	}
	return LeaseInfo{
		Lease:     l,
		Path:      path,
		Held:      held,
		Expired:   expired,
		Remaining: remaining,
	}
}

func readLeaseFromFile(f *os.File) (Lease, bool, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Lease{}, false, err
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return Lease{}, false, err
	}
	return decodeLeaseBytes(raw)
}

func readLeaseFromPath(path string) (Lease, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Lease{}, false, nil
		}
		return Lease{}, false, err
	}
	return decodeLeaseBytes(raw)
}

func decodeLeaseBytes(raw []byte) (Lease, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Lease{}, false, nil
	}
	var l Lease
	if err := json.Unmarshal(trimmed, &l); err != nil {
		return Lease{}, false, err
	}
	return l, true, nil
}

func writeLeaseToFile(f *os.File, lease Lease) error {
	data, err := json.MarshalIndent(lease, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = f.Write(data)
	return err
}

// ---- godev lease CLI target ----

func init() {
	addArgs("lease", "lease status [RESOURCE] | acquire RESOURCE [--agent NAME] [--task DESC] [--ttl 10m] [--wait] | release RESOURCE: hardware & VM resource leases", leaseCmd)
}

func leaseCmd(r *Run, args []string) error {
	return runLeaseCmd(r.ctx, os.Stdout, args)
}

func runLeaseCmd(ctx context.Context, out io.Writer, args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "status":
		return leaseStatusCmd(out, args)
	case "acquire":
		return leaseAcquireCmd(ctx, out, args)
	case "release":
		return leaseReleaseCmd(out, args)
	default:
		return errors.New("usage: godev lease status [RESOURCE] | acquire RESOURCE [--agent NAME] [--task DESC] [--ttl 10m] [--wait] | release RESOURCE")
	}
}

func leaseStatusCmd(out io.Writer, args []string) error {
	var dir string
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			pos = append(pos, a)
			continue
		}
		name, val, ok := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if !ok {
			if i+1 >= len(args) {
				return fmt.Errorf("%s needs a value", a)
			}
			i++
			val = args[i]
		}
		switch name {
		case "dir":
			dir = val
		default:
			return fmt.Errorf("unknown flag %s", a)
		}
	}
	if len(pos) > 1 {
		return errors.New("usage: godev lease status [RESOURCE] [--dir DIR]")
	}
	if len(pos) == 1 {
		info, err := ReadLeaseStatus(dir, pos[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(out, info.String())
		return nil
	}
	list, err := ListLeases(dir)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(out, "no active leases")
		return nil
	}
	for _, info := range list {
		fmt.Fprintln(out, info.String())
	}
	return nil
}

func leaseAcquireCmd(ctx context.Context, out io.Writer, args []string) error {
	var opts LeaseOptions
	var dir string
	var wait bool
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			pos = append(pos, a)
			continue
		}
		trimmed := strings.TrimPrefix(a, "--")
		if trimmed == "wait" {
			wait = true
			continue
		}
		name, val, ok := strings.Cut(trimmed, "=")
		if !ok {
			if i+1 >= len(args) {
				return fmt.Errorf("%s needs a value", a)
			}
			i++
			val = args[i]
		}
		switch name {
		case "agent":
			opts.Agent = val
		case "task":
			opts.Task = val
		case "ttl":
			d, err := time.ParseDuration(val)
			if err != nil || d <= 0 {
				return fmt.Errorf("--ttl: invalid duration %q", val)
			}
			opts.TTL = d
		case "dir":
			dir = val
		case "wait":
			wait = val != "false" && val != "0"
		default:
			return fmt.Errorf("unknown flag %s", a)
		}
	}
	if len(pos) != 1 {
		return errors.New("usage: godev lease acquire RESOURCE [--agent NAME] [--task DESC] [--ttl 10m] [--wait] [--dir DIR]")
	}
	opts.Resource = pos[0]

	var (
		h   *LeaseHandle
		err error
	)
	if wait {
		h, err = WaitLease(ctx, dir, opts)
	} else {
		h, err = AcquireLease(ctx, dir, opts)
	}
	if err != nil {
		return err
	}
	// Persist the lease across CLI exit until `godev lease release` or TTL expiry.
	if err := h.Detach(); err != nil {
		return err
	}
	if h.Lease.Task != "" {
		fmt.Fprintf(out, "acquired %s (agent=%s, task=%s, expires=%s)\n",
			h.Lease.Resource, h.Lease.Agent, h.Lease.Task, h.Lease.ExpiresAt.Format(time.RFC3339))
	} else {
		fmt.Fprintf(out, "acquired %s (agent=%s, expires=%s)\n",
			h.Lease.Resource, h.Lease.Agent, h.Lease.ExpiresAt.Format(time.RFC3339))
	}
	return nil
}

func leaseReleaseCmd(out io.Writer, args []string) error {
	var dir string
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			pos = append(pos, a)
			continue
		}
		name, val, ok := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if !ok {
			if i+1 >= len(args) {
				return fmt.Errorf("%s needs a value", a)
			}
			i++
			val = args[i]
		}
		switch name {
		case "dir":
			dir = val
		default:
			return fmt.Errorf("unknown flag %s", a)
		}
	}
	if len(pos) != 1 {
		return errors.New("usage: godev lease release RESOURCE [--dir DIR]")
	}
	if err := ReleaseLease(dir, pos[0]); err != nil {
		return err
	}
	fmt.Fprintf(out, "released %s\n", pos[0])
	return nil
}
