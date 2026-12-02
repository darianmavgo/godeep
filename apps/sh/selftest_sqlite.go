package sh

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/sqlfs"
	"godeep/kernel/block"
	"godeep/kernel/vfs"
	"godeep/pkg/sqlvfs"
)

// sqliteDB is the database TestSQLite leaves on GODEEPDATA, so it can be
// opened from macOS (sqlite3 /Volumes/GODEEPDATA/selftest.db) as a check
// that godeep wrote a real SQLite file.
const sqliteDB = "selftest.db"

// testSQLite writes a SQLite database to GODEEPDATA, closes it, and reads
// it back with a new connection: rows, a checksum and integrity_check.
func testSQLite(ctx context.Context, env Env) error {
	if env.FS == nil {
		return skipf("no filesystem")
	}
	vol, err := env.FS.Open(ctx, "GODEEPDATA")
	if err != nil {
		return skipf("no GODEEPDATA volume: %v", err)
	}
	res, err := sqliteRoundTrip(ctx, vol, sqliteDB)
	if err != nil {
		return fmt.Errorf("GODEEPDATA (%s): %w", vol.Type(), err)
	}
	fmt.Fprintf(env.out(), "    GODEEPDATA:%s (%s): %s\n", sqliteDB, vol.Type(), res)
	return nil
}

const sqliteRows = 2000

// sqliteRoundTrip creates name on vol (replacing it), fills it, and checks
// it from a second connection. It returns a one-line summary.
func sqliteRoundTrip(ctx context.Context, vol vfs.Volume, name string) (string, error) {
	v, err := sqlvfs.Register(vol)
	if err != nil {
		return "", err
	}
	defer v.Close()
	if w, ok := vol.(vfs.Writable); ok {
		w.Remove(name)
		w.Remove(name + "-journal")
	}

	t0 := time.Now()
	want, err := sqliteWrite(ctx, v.URI(name))
	if err != nil {
		return "", fmt.Errorf("write: %w", err)
	}
	wrote := time.Since(t0)

	t1 := time.Now()
	n, got, err := sqliteRead(ctx, v.URI(name))
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	read := time.Since(t1)
	if n != sqliteRows || got != want {
		return "", fmt.Errorf("read back %d rows, sum %s; wrote %d, sum %s", n, got[:12], sqliteRows, want[:12])
	}
	return fmt.Sprintf("%d rows written in %v, read back in %v, sha256 %s, integrity ok",
		n, wrote.Round(time.Millisecond), read.Round(time.Millisecond), want[:12]), nil
}

func openSQLite(ctx context.Context, uri string) (*sqlite3.Conn, error) {
	db, err := sqlite3.Open(uri)
	if err != nil {
		return nil, err
	}
	db.SetInterrupt(ctx)
	return db, nil
}

// sqliteRow is row i's text: varied lengths, so rows span pages.
func sqliteRow(i int) string {
	return fmt.Sprintf("row %d %x", i, sha256.Sum256(fmt.Appendf(nil, "%d", i)))[:10+i%60]
}

// sqliteWrite makes the table in one transaction and returns the rows' hash.
func sqliteWrite(ctx context.Context, uri string) (string, error) {
	db, err := openSQLite(ctx, uri)
	if err != nil {
		return "", err
	}
	defer db.Close()
	if err := db.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT NOT NULL, n REAL)`); err != nil {
		return "", err
	}
	if err := db.Exec(`BEGIN`); err != nil {
		return "", err
	}
	st, _, err := db.Prepare(`INSERT INTO t (id, name, n) VALUES (?, ?, ?)`)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for i := range sqliteRows {
		s := sqliteRow(i)
		st.BindInt(1, i)
		st.BindText(2, s)
		st.BindFloat(3, float64(i)/3)
		if err := st.Exec(); err != nil {
			st.Close()
			return "", err
		}
		fmt.Fprintf(h, "%d %s\n", i, s)
	}
	if err := st.Close(); err != nil {
		return "", err
	}
	if err := db.Exec(`COMMIT`); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), db.Close()
}

// sqliteRead counts and hashes the rows in a new connection.
func sqliteRead(ctx context.Context, uri string) (int, string, error) {
	db, err := openSQLite(ctx, uri)
	if err != nil {
		return 0, "", err
	}
	defer db.Close()
	st, _, err := db.Prepare(`PRAGMA integrity_check`)
	if err != nil {
		return 0, "", err
	}
	if !st.Step() || st.ColumnText(0) != "ok" {
		msg := st.ColumnText(0)
		st.Close()
		return 0, "", fmt.Errorf("integrity_check: %q %v", msg, st.Err())
	}
	st.Close()

	st, _, err = db.Prepare(`SELECT id, name FROM t ORDER BY id`)
	if err != nil {
		return 0, "", err
	}
	defer st.Close()
	h := sha256.New()
	n := 0
	for st.Step() {
		fmt.Fprintf(h, "%d %s\n", st.ColumnInt(0), st.ColumnText(1))
		n++
	}
	if err := st.Err(); err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// testSQLFS formats an SQLite filesystem (fs/sqlfs on pkg/sqlraw's raw
// layout) on a 32 MiB RAM disk, writes a tree, unmounts, mounts again and
// checks every byte and SQLite's integrity: the whole stack, in the guest.
func testSQLFS(ctx context.Context, env Env) error {
	disk := block.NewMem(4096, (32<<20)/4096)
	t0 := time.Now()
	f, err := sqlfs.Format(ctx, disk, "selftest")
	if err != nil {
		return err
	}
	data := make([]byte, 1<<20+12345) // spans chunks, ends mid-chunk
	for i := range data {
		data[i] = byte(i*7 + i>>11)
	}
	err = f.Mkdir("dir")
	if err == nil {
		err = f.WriteFile("dir/data.bin", data)
	}
	if err == nil {
		err = f.WriteFile("hello.txt", []byte("hello sqlfs\n"))
	}
	if err == nil {
		err = f.Rename("hello.txt", "dir/hello.txt")
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}
	wrote := time.Since(t0)
	t1 := time.Now()
	g, err := sqlfs.Mount(ctx, disk)
	if err != nil {
		return fmt.Errorf("mount: %w", err)
	}
	defer g.Close()
	got, err := g.ReadFile("dir/data.bin")
	if err != nil || !bytes.Equal(got, data) {
		return fmt.Errorf("read back %d of %d bytes: %v", len(got), len(data), err)
	}
	if b, err := g.ReadFile("dir/hello.txt"); err != nil || string(b) != "hello sqlfs\n" {
		return fmt.Errorf("renamed file: %q %v", b, err)
	}
	if err := g.Check(); err != nil {
		return err
	}
	sb := g.Device().Superblock()
	fmt.Fprintf(env.out(), "    sqlfs on a 32M RAM disk: wrote %v, mounted and read back in %v; superblock generation %d, database %dK of %dM\n",
		wrote.Round(time.Millisecond), time.Since(t1).Round(time.Millisecond), sb.Generation, sb.DBLength>>10, sb.DBCapacity>>20)
	return nil
}
