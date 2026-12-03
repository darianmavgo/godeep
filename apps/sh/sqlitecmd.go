//go:build !godeep

package sh

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"godeep/kernel/proc"
	"godeep/pkg/sqlvfs"
)

func init() {
	builtins["sqlite"] = builtin{
		usage: "sqlite VOLUME:PATH SQL [SQL...]   run SQL via modernc.org/sqlite",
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
	v, err := sqlvfs.RegisterModernc(vol)
	if err != nil {
		return err
	}
	defer v.Close()

	db, err := v.Open(rel)
	if err != nil {
		return fmt.Errorf("sqlite: open %s: %w", args[0], err)
	}
	defer db.Close()

	out := env.out()
	for _, stmt := range args[1:] {
		rows, err := db.QueryContext(ctx, stmt)
		if err != nil {
			return fmt.Errorf("sqlite: %w", err)
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			return fmt.Errorf("sqlite: %w", err)
		}
		if len(cols) > 0 {
			fmt.Fprintln(out, strings.Join(cols, "\t"))
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			for rows.Next() {
				if err := rows.Scan(ptrs...); err != nil {
					rows.Close()
					return fmt.Errorf("sqlite: %w", err)
				}
				parts := make([]string, len(cols))
				for i, val := range vals {
					if val == nil {
						parts[i] = "NULL"
					} else if b, ok := val.([]byte); ok {
						parts[i] = string(b)
					} else {
						parts[i] = fmt.Sprint(val)
					}
				}
				fmt.Fprintln(out, strings.Join(parts, "\t"))
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("sqlite: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("sqlite: %w", err)
		}
	}
	return nil
}
