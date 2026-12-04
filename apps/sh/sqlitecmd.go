package sh

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"

	"godeep/kernel/proc"
	"godeep/pkg/sqlvfs"
)

func init() {
	builtins["sqlite"] = builtin{
		usage: "sqlite VOLUME:PATH SQL [SQL...]   run SQL on any SQLite file (ncruces/go-sqlite3)",
		run:   sqliteCmd,
	}
}

func sqliteCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: sqlite VOLUME:PATH SQL [SQL...]")
	}
	if env.FS == nil {
		return errors.New("sqlite: no filesystem")
	}
	volName, rel, ok := strings.Cut(args[0], ":")
	if !ok || volName == "" || rel == "" {
		return fmt.Errorf("sqlite: expected VOLUME:PATH, got %q", args[0])
	}
	vol, err := env.FS.Open(ctx, volName)
	if err != nil {
		return fmt.Errorf("sqlite: open volume %s: %w", volName, err)
	}
	v, err := sqlvfs.Register(vol)
	if err != nil {
		return err
	}
	defer v.Close()

	db, err := sqlite3.Open(v.URI(rel))
	if err != nil {
		return fmt.Errorf("sqlite: open %s: %w", args[0], err)
	}
	defer db.Close()
	db.SetInterrupt(ctx) // kill works mid-query

	out := env.out()
	for _, sql := range args[1:] {
		for rest := strings.TrimSpace(sql); rest != ""; rest = strings.TrimSpace(rest) {
			st, tail, err := db.Prepare(rest)
			if err != nil {
				return fmt.Errorf("sqlite: %w", err)
			}
			rest = tail
			if st == nil { // a comment or a lone ;
				continue
			}
			n := st.ColumnCount()
			if n > 0 {
				cols := make([]string, n)
				for i := range cols {
					cols[i] = st.ColumnName(i)
				}
				fmt.Fprintln(out, strings.Join(cols, "\t"))
			}
			row := make([]string, n)
			for st.Step() {
				for i := range row {
					if st.ColumnType(i) == sqlite3.NULL {
						row[i] = "NULL"
					} else {
						row[i] = st.ColumnText(i)
					}
				}
				fmt.Fprintln(out, strings.Join(row, "\t"))
			}
			err = st.Err()
			if cerr := st.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return fmt.Errorf("sqlite: %w", err)
			}
		}
	}
	return nil
}
