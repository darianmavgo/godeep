package tableshell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"godeep/kernel/tty"
)

// ErrExit is returned by ExecuteLine when the user runs "exit" or "quit".
var ErrExit = errors.New("tableshell: exit")

// ExecFunc runs a shell command, writing its stdout and stderr separately so
// TableShell can record each stream into ts_rows with its invisible stream column.
type ExecFunc func(ctx context.Context, line string, stdout, stderr io.Writer) error

// Config configures a TableShell instance.
type Config struct {
	Store    *Store
	Registry *SchemaRegistry
	TTY      *tty.TTY
	Out      io.Writer
	Exec     ExecFunc
	Prompt   func() string
}

// Shell is an interactive zsh-like shell backed by SQLite.
type Shell struct {
	cfg       Config
	sessionID string
	nextCmdID atomic.Int64
}

// New creates a new TableShell instance.
func New(cfg Config) *Shell {
	if cfg.Registry == nil {
		cfg.Registry = DefaultRegistry()
	}
	if cfg.Prompt == nil {
		cfg.Prompt = func() string { return "tableshell % " }
	}
	return &Shell{
		cfg:       cfg,
		sessionID: fmt.Sprintf("ts-%d", time.Now().UnixNano()),
	}
}

func (s *Shell) out() io.Writer {
	if s.cfg.Out != nil {
		return s.cfg.Out
	}
	if s.cfg.TTY != nil {
		return s.cfg.TTY
	}
	return io.Discard
}

// Run starts the interactive TableShell loop until EOF, exit, or ctx cancellation.
func (s *Shell) Run(ctx context.Context) error {
	if s.cfg.TTY == nil {
		return errors.New("tableshell: interactive mode requires a TTY")
	}
	fmt.Fprintln(s.out(), "TableShell (zsh-like, SQLite-backed, 4 GiB LRU cache) — type 'history', 'sql', 'tables', 'table', 'cache', or 'exit'")
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line, err := s.readLine(ctx)
		if errors.Is(err, tty.ErrInterrupt) {
			continue
		}
		if errors.Is(err, io.EOF) {
			fmt.Fprintln(s.out(), "logout")
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.ExecuteLine(ctx, line); err != nil {
			if errors.Is(err, ErrExit) {
				return nil
			}
			fmt.Fprintf(s.out(), "\x1b[31m%v\x1b[0m\n", err)
		}
	}
}

// ExecuteLine executes one command line, recording stdin, stdout, and stderr
// rows in SQLite and promoting tabular stdout into a 1-level nested SQLite table.
func (s *Shell) ExecuteLine(ctx context.Context, line string) error {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil
	}
	cmdID := s.nextCmdID.Add(1)
	if s.cfg.Store != nil {
		if _, err := s.cfg.Store.AppendRow(ctx, s.sessionID, cmdID, StreamStdin, trimmed); err != nil {
			return err
		}
	}

	fields := strings.Fields(trimmed)
	switch fields[0] {
	case "exit", "quit":
		return ErrExit
	case "history":
		return s.cmdHistory(ctx, fields[1:])
	case "sql":
		q := strings.TrimSpace(strings.TrimPrefix(trimmed, "sql"))
		return s.cmdSQL(ctx, q)
	case "tables":
		return s.cmdTables(ctx)
	case "table":
		return s.cmdTable(ctx, fields[1:])
	case "cache":
		return s.cmdCache(ctx)
	}

	if s.cfg.Exec == nil {
		return fmt.Errorf("tableshell: no command executor configured")
	}

	var stdoutBuf, stderrBuf bytes.Buffer
	execErr := s.cfg.Exec(ctx, trimmed, &stdoutBuf, &stderrBuf)

	// Record and display stderr rows.
	if stderrBuf.Len() > 0 {
		errText := strings.TrimRight(stderrBuf.String(), "\r\n")
		for _, l := range strings.Split(errText, "\n") {
			if s.cfg.Store != nil {
				_, _ = s.cfg.Store.AppendRow(ctx, s.sessionID, cmdID, StreamStderr, l)
			}
		}
		fmt.Fprintf(s.out(), "\x1b[31m%s\x1b[0m\n", errText)
	}

	// Record and display stdout rows (promoting tabular output to a 1-level nested SQLite table).
	if stdoutBuf.Len() > 0 {
		outStr := stdoutBuf.String()
		if parsed := ParseTable(outStr); parsed != nil && s.cfg.Store != nil {
			summary := fmt.Sprintf("[table: %d cols x %d rows]", len(parsed.Headers), len(parsed.Rows))
			rowID, err := s.cfg.Store.AppendRow(ctx, s.sessionID, cmdID, StreamStdout, summary)
			if err == nil {
				tableName, err := s.cfg.Store.CreateNestedTable(ctx, rowID, cmdID, parsed)
				if err == nil {
					fmt.Fprint(s.out(), RenderTable(tableName, parsed.Headers, parsed.Rows))
					return execErr
				}
			}
		}
		outText := strings.TrimRight(outStr, "\r\n")
		for _, l := range strings.Split(outText, "\n") {
			if s.cfg.Store != nil {
				_, _ = s.cfg.Store.AppendRow(ctx, s.sessionID, cmdID, StreamStdout, l)
			}
		}
		fmt.Fprintln(s.out(), outText)
	}

	return execErr
}

func (s *Shell) cmdHistory(ctx context.Context, args []string) error {
	if s.cfg.Store == nil {
		return errors.New("history: no SQLite store")
	}
	stream := StreamStdin
	grep := ""
	limit := 50
	for _, a := range args {
		switch {
		case a == "--all":
			stream = "all"
		case strings.HasPrefix(a, "--stream="):
			stream = strings.TrimPrefix(a, "--stream=")
		case strings.HasPrefix(a, "--grep="):
			grep = strings.TrimPrefix(a, "--grep=")
		case strings.HasPrefix(a, "--limit="):
			if n, err := strconv.Atoi(strings.TrimPrefix(a, "--limit=")); err == nil && n > 0 {
				limit = n
			}
		default:
			if n, err := strconv.Atoi(a); err == nil && n > 0 {
				limit = n
			}
		}
	}
	rows, err := s.cfg.Store.History(ctx, stream, grep, limit)
	if err != nil {
		return err
	}
	headers := []string{"ID", "CMD", "STREAM", "CONTENT", "TABLE"}
	data := make([][]string, 0, len(rows))
	for _, r := range rows {
		data = append(data, []string{
			strconv.FormatInt(r.ID, 10),
			strconv.FormatInt(r.CmdID, 10),
			r.Stream,
			r.Content,
			r.ChildTable,
		})
	}
	fmt.Fprint(s.out(), RenderTable("ts_rows", headers, data))
	return nil
}

func (s *Shell) cmdSQL(ctx context.Context, query string) error {
	if s.cfg.Store == nil {
		return errors.New("sql: no SQLite store")
	}
	if query == "" {
		return errors.New("usage: sql SELECT * FROM ts_rows | current | ts_tables ...")
	}
	cols, rows, err := s.cfg.Store.Query(ctx, query)
	if err != nil {
		return err
	}
	if len(cols) > 0 {
		fmt.Fprint(s.out(), RenderTable("sql", cols, rows))
	}
	return nil
}

func (s *Shell) cmdTables(ctx context.Context) error {
	if s.cfg.Store == nil {
		return errors.New("tables: no SQLite store")
	}
	tbls, err := s.cfg.Store.ListTables(ctx)
	if err != nil {
		return err
	}
	cur := s.cfg.Store.CurrentTable()
	headers := []string{"TABLE", "ACTIVE", "PARENT_ROW", "ROWS", "COLUMNS"}
	data := make([][]string, 0, len(tbls))
	for _, t := range tbls {
		active := ""
		if t.Name == cur {
			active = "*"
		}
		data = append(data, []string{
			t.Name,
			active,
			strconv.FormatInt(t.ParentRowID, 10),
			strconv.FormatInt(t.RowCount, 10),
			strings.Join(t.Columns, ", "),
		})
	}
	fmt.Fprint(s.out(), RenderTable("ts_tables", headers, data))
	return nil
}

func (s *Shell) cmdTable(ctx context.Context, args []string) error {
	if s.cfg.Store == nil {
		return errors.New("table: no SQLite store")
	}
	name := s.cfg.Store.CurrentTable()
	if len(args) > 0 && args[0] != "current" {
		if id, err := strconv.ParseInt(args[0], 10, 64); err == nil {
			name = fmt.Sprintf("ts_out_%d", id)
		} else {
			name = args[0]
		}
	}
	if name == "" {
		return errors.New("table: no active nested table yet")
	}
	cols, rows, err := s.cfg.Store.Query(ctx, fmt.Sprintf("SELECT * FROM %s", quoteIdent(name)))
	if err != nil {
		return err
	}
	fmt.Fprint(s.out(), RenderTable(name, cols, rows))
	return nil
}

func (s *Shell) cmdCache(ctx context.Context) error {
	if s.cfg.Store == nil {
		return errors.New("cache: no SQLite store")
	}
	st, err := s.cfg.Store.Stats(ctx)
	if err != nil {
		return err
	}
	headers := []string{"USED_BYTES", "MAX_BYTES", "ROWS", "TABLES"}
	data := [][]string{{
		strconv.FormatInt(st.TotalBytes, 10),
		strconv.FormatInt(st.MaxBytes, 10),
		strconv.FormatInt(st.RowCount, 10),
		strconv.FormatInt(st.TableCount, 10),
	}}
	fmt.Fprint(s.out(), RenderTable("cache", headers, data))
	return nil
}

// readLine implements a zsh-like raw-mode line editor with SQLite history
// navigation and a precreated command header bar above the prompt when the
// user types "<command> ".
func (s *Shell) readLine(ctx context.Context) (string, error) {
	in, release, err := s.cfg.TTY.Raw()
	if err != nil {
		return "", err
	}
	defer release()

	// Load stdin history from SQLite for Up/Down navigation.
	var hist []string
	if s.cfg.Store != nil {
		if rows, err := s.cfg.Store.History(ctx, StreamStdin, "", 200); err == nil {
			for _, r := range rows {
				hist = append(hist, r.Content)
			}
		}
	}
	histIdx := len(hist)

	var buf []rune
	pos := 0
	headerShown := false
	activeCol := -1
	subIdx := 0

	prompt := s.cfg.Prompt()
	redraw := func() {
		line := string(buf)
		schema, ok := s.cfg.Registry.MatchLine(line)
		var out strings.Builder
		if ok {
			if !headerShown {
				// Reserve a line above the prompt for the precreated header.
				out.WriteString("\r\x1b[2K")
				out.WriteString(schema.RenderHeader(activeCol))
				out.WriteString("\r\n")
				headerShown = true
			} else {
				// Move up 1 line, rewrite header, move back down.
				out.WriteString("\x1b[1A\r\x1b[2K")
				out.WriteString(schema.RenderHeader(activeCol))
				out.WriteString("\r\n")
			}
		} else if headerShown {
			// Clear the header line above.
			out.WriteString("\x1b[1A\r\x1b[2K\r\n")
			headerShown = false
			activeCol = -1
			subIdx = 0
		}
		out.WriteString("\r\x1b[2K")
		out.WriteString(prompt)
		out.WriteString(line)
		if tail := len(buf) - pos; tail > 0 {
			fmt.Fprintf(&out, "\x1b[%dD", tail)
		}
		fmt.Fprint(s.out(), out.String())
	}

	fmt.Fprint(s.out(), prompt)

	readByte := func() (byte, error) {
		select {
		case b, ok := <-in:
			if !ok {
				return 0, io.EOF
			}
			return b, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}

	for {
		b, err := readByte()
		if err != nil {
			return "", err
		}
		switch b {
		case '\r', '\n':
			fmt.Fprint(s.out(), "\r\n")
			return string(buf), nil
		case tty.CtrlC:
			fmt.Fprint(s.out(), "^C\r\n")
			return "", tty.ErrInterrupt
		case tty.CtrlD:
			if len(buf) == 0 {
				fmt.Fprint(s.out(), "\r\n")
				return "", io.EOF
			}
		case 0x01: // ^A Home
			pos = 0
			redraw()
		case 0x05: // ^E End
			pos = len(buf)
			redraw()
		case 0x0c: // ^L Clear
			fmt.Fprint(s.out(), "\x1b[2J\x1b[H")
			headerShown = false
			redraw()
		case 0x15: // ^U Kill line
			buf = buf[:0]
			pos = 0
			activeCol = -1
			redraw()
		case 0x17: // ^W Kill word
			for pos > 0 && buf[pos-1] == ' ' {
				buf = append(buf[:pos-1], buf[pos:]...)
				pos--
			}
			for pos > 0 && buf[pos-1] != ' ' {
				buf = append(buf[:pos-1], buf[pos:]...)
				pos--
			}
			redraw()
		case 0x7f, 0x08: // Backspace
			if pos > 0 {
				buf = append(buf[:pos-1], buf[pos:]...)
				pos--
				redraw()
			}
		case '\t': // Tab across precreated header columns
			line := string(buf)
			if schema, ok := s.cfg.Registry.MatchLine(line); ok {
				nCols := len(schema.Columns())
				if nCols > 0 {
					activeCol = (activeCol + 1) % nCols
					tok := schema.TabValue(activeCol, subIdx)
					if activeCol == 0 {
						subIdx++
					}
					if tok != "" {
						if len(buf) > 0 && buf[len(buf)-1] != ' ' {
							buf = append(buf, ' ')
						}
						buf = append(buf, []rune(tok)...)
						if !strings.HasSuffix(tok, "=") {
							buf = append(buf, ' ')
						}
						pos = len(buf)
					}
					redraw()
				}
			}
		case 0x1b: // Escape sequences (arrows)
			b1, err := readByte()
			if err != nil {
				return "", err
			}
			if b1 != '[' {
				continue
			}
			b2, err := readByte()
			if err != nil {
				return "", err
			}
			switch b2 {
			case 'A': // Up arrow -> older history
				if histIdx > 0 {
					histIdx--
					buf = []rune(hist[histIdx])
					pos = len(buf)
					activeCol = -1
					redraw()
				}
			case 'B': // Down arrow -> newer history
				if histIdx < len(hist) {
					histIdx++
					if histIdx == len(hist) {
						buf = buf[:0]
					} else {
						buf = []rune(hist[histIdx])
					}
					pos = len(buf)
					activeCol = -1
					redraw()
				}
			case 'C': // Right
				if pos < len(buf) {
					pos++
					redraw()
				}
			case 'D': // Left
				if pos > 0 {
					pos--
					redraw()
				}
			}
		default:
			if b >= 0x20 && b < 0x7f {
				buf = append(buf, 0)
				copy(buf[pos+1:], buf[pos:])
				buf[pos] = rune(b)
				pos++
				redraw()
			}
		}
	}
}
