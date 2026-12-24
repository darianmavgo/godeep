// Package sqliter is godeep's app for SQLite files: it shows their tables.
// What it shows is named by a Banquet URL (Banquet), such as
// sample.db/telemetry/-temperature. The window is in sqlitergio.
package sqliter

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

// Open reads the file that target is in, and runs its query.
func Open(ctx context.Context, target string, read func(ctx context.Context, path string) ([]byte, error)) (*Grid, error) {
	b, ok := ParseBanquet(target)
	if !ok {
		b = Banquet{Dataset: strings.TrimPrefix(strings.TrimSpace(target), "file://")} // any other name
	}
	if b.Dataset == "" {
		return nil, fmt.Errorf("sqliter: no file named")
	}
	data, err := read(ctx, b.Dataset)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	g, err := Query(data, b)
	if err != nil {
		return nil, fmt.Errorf("sqliter: %s: %w", b.Dataset, err)
	}
	g.Took = time.Since(start)
	return g, nil
}

// WriteText prints g's rows a line each, and its tables if it has no rows to
// choose from.
func (g *Grid) WriteText(out io.Writer) error {
	w := bufio.NewWriter(out)
	if len(g.Columns) == 0 {
		fmt.Fprintf(w, "%s has no tables\n", g.Banquet.Dataset)
		return w.Flush()
	}
	fmt.Fprintln(w, strings.Join(g.Columns, "\t"))
	for _, r := range g.Rows {
		for i, c := range r {
			if i > 0 {
				w.WriteByte('\t')
			}
			w.WriteString(c.Text)
		}
		w.WriteByte('\n')
	}
	fmt.Fprintf(w, "%s: %d of %d rows", g.Banquet.Table, len(g.Rows), g.Total)
	if len(g.Tables) > 1 {
		names := make([]string, len(g.Tables))
		for i, t := range g.Tables {
			names[i] = t.Name
		}
		fmt.Fprintf(w, "; tables: %s", strings.Join(names, ", "))
	}
	w.WriteByte('\n')
	return w.Flush()
}
