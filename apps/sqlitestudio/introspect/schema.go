package introspect

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// Column describes a single column of a table or view.
type Column struct {
	CID          int
	Name         string
	Type         string
	NotNull      bool
	DefaultValue sql.NullString
	PK           int
}

// Object describes a SQLite schema object (table, view, index, trigger).
type Object struct {
	Type      string
	Name      string
	TableName string
	SQL       string
	RowCount  int64
	Columns   []Column
}

// Schema holds the introspected structure of a local SQLite database.
type Schema struct {
	Tables   []Object
	Views    []Object
	Indexes  []Object
	Triggers []Object
}

// QuoteIdent safely quotes a SQLite identifier with double quotes.
func QuoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// Load reads tables, views, indexes, triggers, column metadata, and row counts.
func Load(ctx context.Context, conn *sql.DB) (*Schema, error) {
	if conn == nil {
		return nil, fmt.Errorf("no database open")
	}

	rows, err := conn.QueryContext(ctx, `
		SELECT type, name, tbl_name, COALESCE(sql, '')
		FROM sqlite_master
		WHERE name NOT LIKE 'sqlite_%'
		ORDER BY type, name COLLATE NOCASE
	`)
	if err != nil {
		return nil, fmt.Errorf("query sqlite_master: %w", err)
	}
	defer rows.Close()

	s := &Schema{}
	for rows.Next() {
		var obj Object
		if err := rows.Scan(&obj.Type, &obj.Name, &obj.TableName, &obj.SQL); err != nil {
			return nil, fmt.Errorf("scan sqlite_master: %w", err)
		}
		switch obj.Type {
		case "table":
			s.Tables = append(s.Tables, obj)
		case "view":
			s.Views = append(s.Views, obj)
		case "index":
			s.Indexes = append(s.Indexes, obj)
		case "trigger":
			s.Triggers = append(s.Triggers, obj)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range s.Tables {
		cols, err := loadColumns(ctx, conn, s.Tables[i].Name)
		if err == nil {
			s.Tables[i].Columns = cols
		}
		var cnt int64
		if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+QuoteIdent(s.Tables[i].Name)).Scan(&cnt); err == nil {
			s.Tables[i].RowCount = cnt
		}
	}
	for i := range s.Views {
		cols, err := loadColumns(ctx, conn, s.Views[i].Name)
		if err == nil {
			s.Views[i].Columns = cols
		}
	}

	return s, nil
}

func loadColumns(ctx context.Context, conn *sql.DB, table string) ([]Column, error) {
	rows, err := conn.QueryContext(ctx, "PRAGMA table_info("+QuoteIdent(table)+")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cols []Column
	for rows.Next() {
		var c Column
		var notNull int
		if err := rows.Scan(&c.CID, &c.Name, &c.Type, &notNull, &c.DefaultValue, &c.PK); err != nil {
			return nil, err
		}
		c.NotNull = notNull != 0
		cols = append(cols, c)
	}
	return cols, rows.Err()
}
