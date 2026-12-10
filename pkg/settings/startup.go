package settings

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// StartupService is one row of startup_services: a shell line godeep runs
// once the boot is done (apps/initd's startd), like a login item.
type StartupService struct {
	Name    string
	Run     string        // the shell command line
	After   string        // the service that must finish first ("": none)
	Delay   time.Duration // waited after the boot (or After) is done
	Enabled bool
	Note    string
	Updated time.Time
}

// StartupServices lists every row, enabled or not, by name.
func (s *Store) StartupServices(ctx context.Context) ([]StartupService, error) {
	var out []StartupService
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT name, run, after, delay_ms, enabled, note, updated FROM startup_services ORDER BY name`)
		if err != nil {
			return err
		}
		defer st.Close()
		for st.Step() {
			v := StartupService{Name: st.ColumnText(0), Run: st.ColumnText(1), After: st.ColumnText(2),
				Delay: time.Duration(st.ColumnInt64(3)) * time.Millisecond, Enabled: st.ColumnInt(4) != 0, Note: st.ColumnText(5)}
			v.Updated, _ = time.Parse(time.RFC3339, st.ColumnText(6))
			out = append(out, v)
		}
		return st.Err()
	})
	return out, err
}

// PutStartupService adds or replaces the row named v.Name.
func (s *Store) PutStartupService(ctx context.Context, v StartupService) error {
	if v.Name == "" || v.Run == "" {
		return errors.New("startup: a service needs a name and a command")
	}
	if v.After == v.Name {
		return fmt.Errorf("startup: %s can't wait for itself", v.Name)
	}
	if v.Delay < 0 {
		return errors.New("startup: negative delay")
	}
	en := "0" // INTEGER affinity stores these as numbers
	if v.Enabled {
		en = "1"
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return exec(db, `INSERT OR REPLACE INTO startup_services (name, run, after, delay_ms, enabled, note, updated) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			v.Name, v.Run, v.After, strconv.FormatInt(v.Delay.Milliseconds(), 10), en, v.Note, time.Now().UTC().Format(time.RFC3339))
	})
}

// DeleteStartupService removes the row named name (no error if absent).
func (s *Store) DeleteStartupService(ctx context.Context, name string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return exec(db, `DELETE FROM startup_services WHERE name = ?`, name)
	})
}

// StartupOrder groups the enabled services into waves: wave 0 waits for
// nothing, each later service waits for its After. A service whose After
// is missing, disabled or part of a loop is returned in skipped with the
// reason instead.
func StartupOrder(all []StartupService) (waves [][]StartupService, skipped map[string]string) {
	skipped = map[string]string{}
	byName := map[string]StartupService{}
	for _, v := range all {
		if v.Enabled {
			byName[v.Name] = v
		}
	}
	level := map[string]int{}
	var depth func(name string, seen map[string]bool) (int, string)
	depth = func(name string, seen map[string]bool) (int, string) {
		if l, ok := level[name]; ok {
			return l, ""
		}
		if seen[name] {
			return 0, "waits in a loop"
		}
		seen[name] = true
		v := byName[name]
		if v.After == "" {
			level[name] = 0
			return 0, ""
		}
		if _, ok := byName[v.After]; !ok {
			return 0, "waits for " + v.After + ", which is missing or disabled"
		}
		l, why := depth(v.After, seen)
		if why != "" {
			return 0, why
		}
		level[name] = l + 1
		return l + 1, ""
	}
	for _, v := range all {
		if !v.Enabled {
			continue
		}
		l, why := depth(v.Name, map[string]bool{})
		if why != "" {
			skipped[v.Name] = why
			continue
		}
		for len(waves) <= l {
			waves = append(waves, nil)
		}
		waves[l] = append(waves[l], v)
	}
	return waves, skipped
}
