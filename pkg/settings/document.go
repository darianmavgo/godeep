package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/darianmavgo/mksqlite/converters"
	"github.com/darianmavgo/mksqlite/converters/common"
	_ "github.com/darianmavgo/mksqlite/converters/csv"
	_ "github.com/darianmavgo/mksqlite/converters/txt"
	"github.com/darianmavgo/mksqlite/sink"
	"github.com/ncruces/go-sqlite3"

	"godeep/pkg/settings/doctree"
)

// Extensions projected into tables (doctree, or mksqlite for csv and txt). Anything else stays text in
// config.files, the way WriteConfig stores it.
var documentExt = map[string]string{
	".csv":  "csv",
	".ini":  "ini",
	".json": "json",
	".toml": "toml",
	".txt":  "txt",
	".xml":  "xml",
	".yaml": "yaml",
	".yml":  "yaml",
}

// coreTables are never created or dropped as a document projection.
var coreTables = map[string]bool{
	"settings":        true,
	"cache":           true,
	"images":          true,
	"fonts":           true,
	"document_tables": true,
}

var sqlIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ImportDocument stores data as config file name and, when name's extension
// is one that projects, rebuilds that document's tables in the same
// transaction. ReadConfig returns data unchanged. A name whose stem would
// be settings, cache, images, fonts, or document_tables is refused.
func (s *Store) ImportDocument(ctx context.Context, name string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if name == "" || strings.ContainsAny(name, ":") {
		return fmt.Errorf("settings: bad config file name %q", name)
	}
	if !utf8.Valid(data) {
		return fmt.Errorf("settings: config file %s isn't UTF-8 text", name)
	}
	if _, err := documentPrefix(name); err != nil {
		return err
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return importDocument(ctx, db, s.writeTarget(ConfigFiles), name, data)
	})
}

func importDocument(ctx context.Context, db *sqlite3.Conn, target, name string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	prefix, err := documentPrefix(name)
	if err != nil {
		return err
	}
	body, err := json.Marshal(string(data))
	if err != nil {
		return err
	}
	if err := put(db, target, ConfigFiles, map[string][]byte{name: body}, true); err != nil {
		return err
	}
	driver, project := documentExt[strings.ToLower(path.Ext(name))]
	if !project {
		return dropDocumentTables(ctx, db, name)
	}
	conv, err := openDocument(driver, data, prefix)
	if err != nil {
		return fmt.Errorf("settings: %s: %w", name, err)
	}
	stream, ok := conv.(common.StreamConverter)
	if !ok {
		return fmt.Errorf("settings: %s: converter %s does not stream SQL", name, driver)
	}
	tables := conv.GetTableNames()
	for _, table := range tables {
		if !safeDocTable(table, prefix) {
			return fmt.Errorf("settings: document %q: table %s is refused", name, table)
		}
	}
	if err := dropDocumentTables(ctx, db, name); err != nil {
		return err
	}
	batch := &docBatch{db: db, prefix: prefix}
	if err := sink.Stream(ctx, stream, batch, sink.Options{IfExists: sink.Replace}); err != nil {
		return fmt.Errorf("settings: %s: %w", name, err)
	}
	if len(tables) == 0 {
		return nil
	}
	st, _, err := db.Prepare(`INSERT INTO document_tables (path, table_name) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, table := range tables {
		if err := ctx.Err(); err != nil {
			return err
		}
		st.BindText(1, name)
		st.BindText(2, table)
		if err := st.Exec(); err != nil {
			return err
		}
		st.Reset()
	}
	return st.Err()
}

// openDocument projects data with doctree for the tree formats (json, yaml,
// toml, xml, ini) and with mksqlite's own converters for csv and txt.
func openDocument(driver string, data []byte, prefix string) (common.RowProvider, error) {
	for _, f := range doctree.Formats {
		if f == driver {
			return doctree.Open(driver, data, prefix)
		}
	}
	return converters.Open(driver, bytes.NewReader(data), &common.ConversionConfig{TableName: prefix})
}

// documentPrefix is doc_ plus the sanitized stem. A stem that is a core
// table name is refused, so the projection cannot be called settings or cache.
func documentPrefix(name string) (string, error) {
	stem := strings.TrimSuffix(name, path.Ext(name))
	if stem == "" || stem == "." {
		stem = name
	}
	id := common.GenTableNames([]string{stem})[0]
	full := common.GenTableNames([]string{name})[0]
	if coreTables[id] || coreTables[full] {
		shadow := id
		if coreTables[full] {
			shadow = full
		}
		return "", fmt.Errorf("settings: document %q would shadow table %s", name, shadow)
	}
	prefix := "doc_" + id
	if !safeDocTable(prefix, prefix) {
		return "", fmt.Errorf("settings: document %q would shadow a table", name)
	}
	return prefix, nil
}

func safeDocTable(name, prefix string) bool {
	if !sqlIdent.MatchString(name) || coreTables[name] || !strings.HasPrefix(name, "doc_") {
		return false
	}
	return name == prefix || strings.HasPrefix(name, prefix+"_")
}

func dropDocumentTables(ctx context.Context, db *sqlite3.Conn, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	st, _, err := db.Prepare(`SELECT table_name FROM document_tables WHERE path = ?`)
	if err != nil {
		return err
	}
	st.BindText(1, name)
	var tables []string
	for st.Step() {
		tables = append(tables, st.ColumnText(0))
	}
	err = st.Err()
	st.Close()
	if err != nil {
		return err
	}
	for _, table := range tables {
		if !sqlIdent.MatchString(table) || coreTables[table] || !strings.HasPrefix(table, "doc_") {
			return fmt.Errorf("settings: refusing to drop %s", table)
		}
		if err := db.Exec("DROP TABLE IF EXISTS " + table); err != nil {
			return err
		}
	}
	return exec(db, `DELETE FROM document_tables WHERE path = ?`, name)
}

// docBatch runs a document's SQL on the settings connection. Every
// statement names a doc_ table for this document. sink.Replace's DROP is
// the same check, so a core table is never dropped.
type docBatch struct {
	db     *sqlite3.Conn
	prefix string
}

func (b *docBatch) ExecBatch(ctx context.Context, stmts []string) error {
	for _, stmt := range stmts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := b.allow(stmt); err != nil {
			return err
		}
		if err := b.db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func (b *docBatch) allow(stmt string) error {
	verb, name, ok := stmtTable(stmt)
	if !ok || (verb != "DROP" && verb != "CREATE" && verb != "INSERT") || !safeDocTable(name, b.prefix) {
		return fmt.Errorf("settings: refused statement %q", stmt)
	}
	return nil
}

func stmtTable(stmt string) (verb, name string, ok bool) {
	s := strings.TrimSpace(stmt)
	upper := strings.ToUpper(s)
	switch {
	case strings.HasPrefix(upper, "DROP TABLE IF EXISTS "):
		name = strings.TrimSpace(s[len("DROP TABLE IF EXISTS "):])
		verb = "DROP"
	case strings.HasPrefix(upper, "DROP TABLE "):
		name = strings.TrimSpace(s[len("DROP TABLE "):])
		verb = "DROP"
	case strings.HasPrefix(upper, "CREATE TABLE IF NOT EXISTS "):
		name = strings.TrimSpace(s[len("CREATE TABLE IF NOT EXISTS "):])
		verb = "CREATE"
	case strings.HasPrefix(upper, "CREATE TABLE "):
		name = strings.TrimSpace(s[len("CREATE TABLE "):])
		verb = "CREATE"
	case strings.HasPrefix(upper, "INSERT INTO "):
		name = strings.TrimSpace(s[len("INSERT INTO "):])
		verb = "INSERT"
	default:
		return "", "", false
	}
	if i := strings.IndexAny(name, " ("); i >= 0 {
		name = name[:i]
	}
	return verb, name, name != ""
}
