package tableshell

import (
	"fmt"
	"strings"
)

// CommandSchema describes a command's precreated header above the prompt:
// column 0 is always SUBCOMMAND (populated from Subcommands), and columns 1..N
// are the named arguments (Args) that the user can Tab to.
type CommandSchema struct {
	Name        string
	Subcommands []string
	Args        []string
}

// Columns returns the header column labels: ["SUBCOMMAND", arg1, arg2, ...].
func (c CommandSchema) Columns() []string {
	cols := make([]string, 0, 1+len(c.Args))
	subLabel := "SUBCOMMAND"
	if len(c.Subcommands) > 0 {
		preview := c.Subcommands
		if len(preview) > 3 {
			preview = preview[:3]
		}
		subLabel = "SUBCOMMAND(" + strings.Join(preview, "|") + ")"
	}
	cols = append(cols, subLabel)
	cols = append(cols, c.Args...)
	return cols
}

// RenderHeader renders the precreated header line above the command prompt,
// highlighting activeCol (0-based; -1 means no column highlighted).
func (c CommandSchema) RenderHeader(activeCol int) string {
	cols := c.Columns()
	var b strings.Builder
	b.WriteString("\x1b[2m┌ \x1b[0m")
	for i, col := range cols {
		if i > 0 {
			b.WriteString("\x1b[2m │ \x1b[0m")
		}
		if i == activeCol {
			fmt.Fprintf(&b, "\x1b[1;7m %s \x1b[0m", col)
		} else {
			fmt.Fprintf(&b, "\x1b[36m%s\x1b[0m", col)
		}
	}
	b.WriteString("\x1b[2m ┐\x1b[0m")
	return b.String()
}

// TabValue returns the token to insert when tabbing into col.
// For col == 0 (SUBCOMMAND), subIdx selects which subcommand to insert.
// For col >= 1, it returns the named arg for that column.
func (c CommandSchema) TabValue(col, subIdx int) string {
	if col == 0 {
		if len(c.Subcommands) == 0 {
			return ""
		}
		return c.Subcommands[subIdx%len(c.Subcommands)]
	}
	argIdx := col - 1
	if argIdx >= 0 && argIdx < len(c.Args) {
		return c.Args[argIdx]
	}
	return ""
}

// SchemaRegistry holds command schemas for precreated headers.
type SchemaRegistry struct {
	schemas map[string]CommandSchema
}

// DefaultRegistry returns a registry pre-populated with TableShell and GoDeep
// command schemas.
func DefaultRegistry() *SchemaRegistry {
	r := &SchemaRegistry{schemas: make(map[string]CommandSchema)}
	defaults := []CommandSchema{
		{
			Name:        "history",
			Subcommands: []string{"show", "search", "clear"},
			Args:        []string{"--stream=", "--grep=", "--limit="},
		},
		{
			Name:        "sql",
			Subcommands: []string{"SELECT", "PRAGMA", "EXPLAIN"},
			Args:        []string{"FROM ts_rows", "FROM current", "FROM ts_tables", "LIMIT"},
		},
		{
			Name:        "table",
			Subcommands: []string{"current", "list", "schema"},
			Args:        []string{"--id=", "--limit="},
		},
		{
			Name:        "tables",
			Subcommands: []string{"list"},
			Args:        []string{"--limit="},
		},
		{
			Name:        "cache",
			Subcommands: []string{"stats"},
			Args:        []string{"--max="},
		},
		{
			Name:        "ls",
			Subcommands: []string{"-la", "-l", "-a"},
			Args:        []string{"-l", "-a", "-h", "PATH"},
		},
		{
			Name:        "ps",
			Subcommands: []string{"all", "tree"},
			Args:        []string{"-a", "-v"},
		},
		{
			Name:        "top",
			Subcommands: []string{"once", "live"},
			Args:        []string{"-n", "-d"},
		},
		{
			Name:        "git",
			Subcommands: []string{"status", "log", "diff", "add", "commit", "branch", "checkout", "pull", "push"},
			Args:        []string{"-m", "--all", "--stat", "--oneline"},
		},
		{
			Name:        "dmesg",
			Subcommands: []string{"tail", "follow"},
			Args:        []string{"-f", "-n", "WORD"},
		},
		{
			Name:        "sqlite",
			Subcommands: []string{"query", "tables"},
			Args:        []string{"VOLUME:PATH", "SQL"},
		},
		{
			Name:        "curl",
			Subcommands: []string{"GET", "POST", "HEAD"},
			Args:        []string{"-X", "-H", "-d", "-i", "-o"},
		},
		{
			Name:        "ssh",
			Subcommands: []string{"connect"},
			Args:        []string{"-p", "-i", "-L", "USER@HOST"},
		},
		{
			Name:        "settings",
			Subcommands: []string{"get", "set", "ls", "sql"},
			Args:        []string{"--ns=", "--key=", "--target="},
		},
		{
			Name:        "wifi",
			Subcommands: []string{"scan", "status", "connect", "list"},
			Args:        []string{"--ssid=", "--pass="},
		},
		{
			Name:        "focus",
			Subcommands: []string{"start", "stop", "status", "block", "allow"},
			Args:        []string{"--duration=", "--site="},
		},
		{
			Name:        "df",
			Subcommands: []string{"all"},
			Args:        []string{"-h"},
		},
		{
			Name:        "lsblk",
			Subcommands: []string{"all"},
			Args:        []string{"-f"},
		},
		{
			Name:        "lsdev",
			Subcommands: []string{"all"},
			Args:        []string{"-v"},
		},
	}
	for _, s := range defaults {
		r.Register(s)
	}
	return r
}

// Register adds or replaces a command schema.
func (r *SchemaRegistry) Register(s CommandSchema) {
	if s.Name == "" {
		return
	}
	r.schemas[s.Name] = s
}

// Lookup returns the schema for cmd, if registered.
func (r *SchemaRegistry) Lookup(cmd string) (CommandSchema, bool) {
	s, ok := r.schemas[cmd]
	return s, ok
}

// MatchLine inspects the current input line. When the user has typed
// "<command> " (a recognized command followed by at least one space), it
// returns the matching CommandSchema and true.
func (r *SchemaRegistry) MatchLine(line string) (CommandSchema, bool) {
	sp := strings.IndexByte(line, ' ')
	if sp <= 0 {
		return CommandSchema{}, false
	}
	cmd := line[:sp]
	return r.Lookup(cmd)
}
