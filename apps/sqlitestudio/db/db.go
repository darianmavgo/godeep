package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"sync"

	_ "github.com/ncruces/go-sqlite3/driver"
)

// Manager owns a single local SQLite database connection.
type Manager struct {
	mu       sync.RWMutex
	db       *sql.DB
	path     string
	readOnly bool
}

// NewManager creates an unopened Manager.
func NewManager() *Manager {
	return &Manager{}
}

// Open closes any existing connection and opens a local SQLite file.
func (m *Manager) Open(ctx context.Context, path string, readOnly bool) error {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve path: %w", err)
	}

	dsn := buildDSN(absPath, readOnly)
	conn, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return fmt.Errorf("open sqlite: %w", err)
	}
	conn.SetMaxOpenConns(1)

	if err := conn.PingContext(ctx); err != nil {
		_ = conn.Close()
		return fmt.Errorf("ping sqlite: %w", err)
	}

	m.mu.Lock()
	old := m.db
	m.db = conn
	m.path = absPath
	m.readOnly = readOnly
	m.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	return nil
}

// Close closes the active database connection, if any.
func (m *Manager) Close() error {
	m.mu.Lock()
	conn := m.db
	m.db = nil
	m.path = ""
	m.mu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
}

// DB returns the active *sql.DB (or nil if none is open).
func (m *Manager) DB() *sql.DB {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.db
}

// Path returns the currently open local file path.
func (m *Manager) Path() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.path
}

// ReadOnly reports whether the database was opened read-only.
func (m *Manager) ReadOnly() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.readOnly
}

func buildDSN(absPath string, readOnly bool) string {
	slashed := filepath.ToSlash(absPath)
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	if readOnly {
		q.Set("mode", "ro")
		q.Add("_pragma", "query_only(1)")
	}
	u := url.URL{
		Scheme:   "file",
		Opaque:   slashed,
		RawQuery: q.Encode(),
	}
	return u.String()
}
