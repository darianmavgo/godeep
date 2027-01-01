package winshell

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"godeep/pkg/settings"
)

// JournalNS is the godeep.db namespace storing transactional rollback entries.
const JournalNS = "godeep/pkg/winshell/journal"

// ConfigNS is the godeep.db namespace storing ShellConfig.
const ConfigNS = "godeep/pkg/winshell/config"

// JournalKind identifies what kind of Windows state a journal record captures.
type JournalKind string

const (
	JournalRegString JournalKind = "reg_string"
	JournalRegDword  JournalKind = "reg_dword"
	JournalIFEO      JournalKind = "ifeo"
	JournalTaskbar   JournalKind = "taskbar"
	JournalWorkArea  JournalKind = "workarea"
)

// JournalEntry records a system setting's exact previous value BEFORE GoDeep
// modifies it, so Rollback can restore Windows cleanly in reverse order.
type JournalEntry struct {
	Seq       int64       `json:"seq"`
	Component string      `json:"component"` // e.g. "ifeo:taskmgr", "bar", "startup"
	Kind      JournalKind `json:"kind"`
	Target    string      `json:"target"` // registry path or target identifier
	Name      string      `json:"name"`   // registry value name
	Existed   bool        `json:"existed"`
	OldString string      `json:"old_string,omitempty"`
	OldDword  uint32      `json:"old_dword,omitempty"`
	NewString string      `json:"new_string,omitempty"`
	NewDword  uint32      `json:"new_dword,omitempty"`
	Timestamp string      `json:"timestamp"`
	Note      string      `json:"note,omitempty"`
}

// IsUCPDProtected returns true when a Windows registry target/value is guarded
// by Microsoft's UserChoice Protection Driver (UCPD.sys on Win11 24H2+), where
// ERROR_ACCESS_DENIED must degrade to a soft warning instead of failing.
func IsUCPDProtected(keyPath, valueName string) bool {
	val := strings.ToLower(strings.TrimSpace(valueName))
	if val == "searchboxtaskbarmode" || val == "taskbarda" {
		return true
	}
	norm := strings.ReplaceAll(strings.ToLower(keyPath), "/", `\`)
	for _, seg := range strings.Split(norm, `\`) {
		if seg == "userchoice" || seg == "userchoicelatest" {
			return true
		}
	}
	return false
}

// Journal provides an ordered, persistent transactional log in godeep.db.
type Journal struct {
	mu    sync.Mutex
	store *settings.Store
	mem   []JournalEntry // fallback when store is nil (unit tests / no-disk mode)
	seq   int64
}

// OpenJournal creates a Journal backed by godeep.db (or in-memory if st is nil).
func OpenJournal(st *settings.Store) *Journal {
	return &Journal{store: st}
}

// Record appends a pre-change backup entry before any Windows mutation occurs.
func (j *Journal) Record(ctx context.Context, e JournalEntry) (JournalEntry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if j.store != nil {
		existing, err := j.listLocked(ctx)
		if err == nil && len(existing) > 0 {
			last := existing[len(existing)-1].Seq
			if last > j.seq {
				j.seq = last
			}
		}
	}
	j.seq++
	e.Seq = j.seq
	if e.Timestamp == "" {
		e.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	if j.store == nil {
		j.mem = append(j.mem, e)
		return e, nil
	}
	key := fmt.Sprintf("%020d", e.Seq)
	if err := settings.ForPackage[JournalEntry](j.store, JournalNS).Put(ctx, key, e); err != nil {
		return JournalEntry{}, err
	}
	return e, nil
}

// List returns all journal entries ordered from oldest to newest.
func (j *Journal) List(ctx context.Context) ([]JournalEntry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.listLocked(ctx)
}

func (j *Journal) listLocked(ctx context.Context) ([]JournalEntry, error) {
	if j.store == nil {
		out := make([]JournalEntry, len(j.mem))
		copy(out, j.mem)
		return out, nil
	}
	m, err := settings.ForPackage[JournalEntry](j.store, JournalNS).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]JournalEntry, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, k int) bool { return out[i].Seq < out[k].Seq })
	return out, nil
}

// Delete removes one journal entry after it has been rolled back.
func (j *Journal) Delete(ctx context.Context, seq int64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.store == nil {
		out := j.mem[:0]
		for _, e := range j.mem {
			if e.Seq != seq {
				out = append(out, e)
			}
		}
		j.mem = out
		return nil
	}
	key := fmt.Sprintf("%020d", seq)
	return settings.ForPackage[JournalEntry](j.store, JournalNS).Delete(ctx, key)
}

// RollbackEntries returns entries matching component (or all if component == "")
// in strict reverse chronological order (LIFO) so undo restores nested changes safely.
func RollbackOrder(entries []JournalEntry, component string) []JournalEntry {
	var out []JournalEntry
	for i := len(entries) - 1; i >= 0; i-- {
		if component == "" || entries[i].Component == component {
			out = append(out, entries[i])
		}
	}
	return out
}

// LoadConfig reads ShellConfig from godeep.db, falling back to DefaultShellConfig.
func LoadConfig(ctx context.Context, st *settings.Store) ShellConfig {
	def := DefaultShellConfig()
	if st == nil {
		return def
	}
	cfg, ok, err := settings.ForPackage[ShellConfig](st, ConfigNS).Get(ctx, "current")
	if err != nil || !ok {
		return def
	}
	if cfg.BarHeightPx < 24 || cfg.BarHeightPx > 96 {
		cfg.BarHeightPx = def.BarHeightPx
	}
	if cfg.BarEdge == "" {
		cfg.BarEdge = def.BarEdge
	}
	if cfg.TileMode == "" {
		cfg.TileMode = def.TileMode
	}
	if cfg.TileGapPx < 0 || cfg.TileGapPx > 48 {
		cfg.TileGapPx = def.TileGapPx
	}
	return cfg
}

// SaveConfig persists ShellConfig into godeep.db.
func SaveConfig(ctx context.Context, st *settings.Store, cfg ShellConfig) error {
	if st == nil {
		return nil
	}
	return settings.ForPackage[ShellConfig](st, ConfigNS).Put(ctx, "current", cfg)
}
