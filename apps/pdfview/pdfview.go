package pdfview

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{
		Name:  "pdfview",
		Usage: "pdfview [--info] [--page N] FILE: inspect PDF metadata or extract page text",
		Main:  Run,
	})
}

// Run is the built-in program entry point for `pdfview`.
func Run(ctx context.Context, p *proc.Proc) error {
	return RunWithReader(ctx, p.Args, func(path string) ([]byte, error) {
		if path == "-" {
			return io.ReadAll(p.Stdin)
		}
		return os.ReadFile(path)
	}, p.Stdout)
}

// RunWithReader executes the pdfview CLI using readFile to load the PDF bytes,
// writing metadata or extracted page text to w.
func RunWithReader(ctx context.Context, args []string, readFile func(string) ([]byte, error), w io.Writer) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	infoOnly := false
	pageNum := 0
	var filePath string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--info" || arg == "-i":
			infoOnly = true
		case (arg == "--page" || arg == "-p") && i+1 < len(args):
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 {
				return fmt.Errorf("pdfview: invalid page number %q", args[i])
			}
			pageNum = n
		case strings.HasPrefix(arg, "--page="):
			val := strings.TrimPrefix(arg, "--page=")
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 {
				return fmt.Errorf("pdfview: invalid page number %q", val)
			}
			pageNum = n
		case strings.HasPrefix(arg, "-") && arg != "-":
			return fmt.Errorf("usage: pdfview [--info] [--page N] FILE")
		default:
			if filePath != "" {
				return fmt.Errorf("usage: pdfview [--info] [--page N] FILE")
			}
			filePath = arg
		}
	}

	if filePath == "" {
		return fmt.Errorf("usage: pdfview [--info] [--page N] FILE")
	}
	if readFile == nil {
		return fmt.Errorf("pdfview: no file reader configured")
	}

	data, err := readFile(filePath)
	if err != nil {
		return fmt.Errorf("pdfview: %w", err)
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	doc, err := Parse(data)
	if err != nil {
		return fmt.Errorf("pdfview: %w", err)
	}

	if infoOnly {
		return WriteInfo(w, filePath, doc)
	}

	if pageNum > 0 {
		if pageNum > len(doc.Pages) {
			return fmt.Errorf("pdfview: page %d out of range (1..%d)", pageNum, len(doc.Pages))
		}
		_, err := fmt.Fprintln(w, doc.Pages[pageNum-1].Text)
		return err
	}

	for i, pg := range doc.Pages {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if len(doc.Pages) > 1 {
			if i > 0 {
				fmt.Fprintln(w)
			}
			fmt.Fprintf(w, "--- Page %d / %d ---\n", pg.Number, len(doc.Pages))
		}
		if pg.Text != "" {
			fmt.Fprintln(w, pg.Text)
		}
	}
	return nil
}

// WriteInfo writes a human-readable summary of doc's metadata to w.
func WriteInfo(w io.Writer, path string, doc *Document) error {
	fmt.Fprintf(w, "File:    %s\n", path)
	if doc.Version != "" {
		fmt.Fprintf(w, "Version: PDF %s\n", doc.Version)
	}
	if doc.Title != "" {
		fmt.Fprintf(w, "Title:   %s\n", doc.Title)
	}
	if doc.Author != "" {
		fmt.Fprintf(w, "Author:  %s\n", doc.Author)
	}
	fmt.Fprintf(w, "Pages:   %d\n", len(doc.Pages))
	if len(doc.Pages) > 0 {
		p := doc.Pages[0]
		fmt.Fprintf(w, "Size:    %.0f x %.0f pt\n", p.Width, p.Height)
	}
	return nil
}
