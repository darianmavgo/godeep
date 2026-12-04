package sqlvfs

import (
	"errors"

	"testing"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/memfs"
	gvfs "godeep/kernel/vfs"
)

func exec(t *testing.T, db *sqlite3.Conn, sql string) {
	t.Helper()
	if err := db.Exec(sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func count(t *testing.T, db *sqlite3.Conn) int {
	t.Helper()
	st, _, err := db.Prepare(`SELECT count(*), sum(length(b)) FROM t`)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if !st.Step() {
		t.Fatal(st.Err())
	}
	return st.ColumnInt(0)
}

// Two connections to one file share its locks: a writer holding RESERVED
// keeps the other from writing, and readers see the commit.
func TestTwoConnections(t *testing.T) {
	v, err := Register(memfs.New("GODEEPDATA"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	a, err := sqlite3.Open(v.URI("two.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := sqlite3.Open(v.URI("two.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	exec(t, a, `CREATE TABLE t (b BLOB)`)
	exec(t, a, `BEGIN IMMEDIATE; INSERT INTO t VALUES (x'01')`)
	if err := b.Exec(`BEGIN IMMEDIATE`); !errors.Is(err, sqlite3.BUSY) {
		t.Fatalf("second writer: %v, want BUSY", err)
	}
	if n := count(t, b); n != 0 {
		t.Fatalf("reader sees %d uncommitted rows", n)
	}
	exec(t, a, `COMMIT`)
	if n := count(t, b); n != 1 {
		t.Fatalf("reader sees %d rows after commit", n)
	}
	exec(t, b, `INSERT INTO t VALUES (x'02')`)
	if n := count(t, a); n != 2 {
		t.Fatalf("first sees %d rows", n)
	}
}

func TestReadOnlyVolume(t *testing.T) {
	if _, err := Register(gvfs.ReadOnly(memfs.New("x"))); err == nil {
		t.Fatal("registered a read-only volume")
	}
}

func TestMissingFileWithoutCreate(t *testing.T) {
	v, err := Register(memfs.New("x"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	db, err := sqlite3.OpenFlags(v.URI("nope.db"), sqlite3.OPEN_READWRITE|sqlite3.OPEN_URI)
	if err == nil {
		db.Close()
		t.Fatal("opened a missing file without OPEN_CREATE")
	}
}

// Two VFSes registered on the same volume (two owners of one database:
// the Bluetooth host and a shell) share the volume's locks.
func TestTwoRegistrationsShareLocks(t *testing.T) {
	vol := memfs.New("GODEEPDATA")
	v1, err := Register(vol)
	if err != nil {
		t.Fatal(err)
	}
	defer v1.Close()
	v2, err := Register(vol)
	if err != nil {
		t.Fatal(err)
	}
	a, err := sqlite3.Open(v1.URI("shared.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := sqlite3.Open(v2.URI("shared.db"))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, a, `CREATE TABLE t (b BLOB)`)
	exec(t, a, `BEGIN IMMEDIATE; INSERT INTO t VALUES (x'01')`)
	if err := b.Exec(`BEGIN IMMEDIATE`); !errors.Is(err, sqlite3.BUSY) {
		t.Fatalf("writer through the second registration: %v, want BUSY", err)
	}
	exec(t, a, `COMMIT`)
	if n := count(t, b); n != 1 {
		t.Fatalf("second registration sees %d rows, want 1", n)
	}
	b.Close()
	v2.Close() // the first registration keeps the table
	if err := a.Exec(`INSERT INTO t VALUES (x'02')`); err != nil {
		t.Fatal(err)
	}
	// a different volume has its own table
	v3, err := Register(memfs.New("OTHER"))
	if err != nil {
		t.Fatal(err)
	}
	defer v3.Close()
	if v3.lt == v1.lt {
		t.Fatal("two volumes share a lock table")
	}
}
