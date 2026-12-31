package gomium

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"godeep/pkg/settings"
)

// AboutImport reports whether the CLI switches ask to list or run an import
// instead of opening a window.
func (o *CLIOptions) AboutImport() bool {
	return o.ListImportSources || o.Import || o.ImportFrom != "" || o.ImportBookmarks != ""
}

// RunImport handles --list-import-sources, --import, --import-from, and
// --import-bookmarks on the command line.
func RunImport(ctx context.Context, o *CLIOptions, st *settings.Store, out io.Writer) error {
	if o.ListImportSources {
		sources := DiscoverImportSources()
		if len(sources) == 0 {
			_, err := fmt.Fprintln(out, "No installed browser profiles found.")
			return err
		}
		for _, s := range sources {
			var has []string
			if s.HasBookmarks {
				has = append(has, "bookmarks")
			}
			if s.HasSettings {
				has = append(has, "settings")
			}
			if s.HasHistory {
				has = append(has, "history")
			}
			if _, err := fmt.Fprintf(out, "%s\t%s\t(%s)\n", s.ID, s.Label(), strings.Join(has, ", ")); err != nil {
				return err
			}
		}
		return nil
	}
	if st == nil {
		return errors.New("no godeep.db store available to import into")
	}
	if o.ImportBookmarks != "" {
		res, err := ImportBookmarksHTMLFile(ctx, st, o.ImportBookmarks)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, res.Summary())
		return err
	}
	src, err := FindImportSource(o.ImportFrom)
	if err != nil {
		return err
	}
	res, err := ImportProfile(ctx, st, src, ImportOptions{
		Bookmarks: true,
		Settings:  true,
		History:   true,
		Mode:      o.Mode,
	})
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, res.Summary()); err != nil {
		return err
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(out, "warning: %s\n", w)
	}
	return nil
}
