package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/ncruces/go-sqlite3/driver"
)

const schemaSQL = `
PRAGMA foreign_keys = ON;

-- One row per vocabulary term. domain is which field the word comes from.
-- godeep_status is how this repository treats the concept today, grounded
-- in the tree (not a wish). source_refs lists the files or doc sections.
CREATE TABLE terms (
  id INTEGER PRIMARY KEY,
  term TEXT NOT NULL UNIQUE COLLATE NOCASE,
  domain TEXT NOT NULL CHECK (domain IN ('os', 'go', 'both')),
  category TEXT NOT NULL,
  definition TEXT NOT NULL,
  godeep_mapping TEXT NOT NULL,
  godeep_status TEXT NOT NULL CHECK (godeep_status IN (
    'implemented', 'partial', 'planned', 'not applicable', 'missing'
  )),
  source_refs TEXT NOT NULL
);

CREATE TABLE aliases (
  term_id INTEGER NOT NULL REFERENCES terms(id) ON DELETE CASCADE,
  alias TEXT NOT NULL COLLATE NOCASE,
  PRIMARY KEY (term_id, alias)
);
CREATE UNIQUE INDEX aliases_alias ON aliases(alias);

-- kind is replaces, implements, part_of, contrasts, requires, or uses.
-- Direction is term_id --kind--> related_term_id ("process replaces address space" is wrong;
-- read it as "term_id <kind> related_term_id").
CREATE TABLE relations (
  term_id INTEGER NOT NULL REFERENCES terms(id) ON DELETE CASCADE,
  related_term_id INTEGER NOT NULL REFERENCES terms(id) ON DELETE CASCADE,
  kind TEXT NOT NULL CHECK (kind IN (
    'replaces', 'implements', 'part_of', 'contrasts', 'requires', 'uses'
  )),
  PRIMARY KEY (term_id, related_term_id, kind),
  CHECK (term_id <> related_term_id)
);

-- Classic OS concept paired with the Go ecosystem mechanism godeep uses
-- or could use for it. The view go_os_mappings is the readable form.
CREATE TABLE os_go_pair (
  os_term_id INTEGER NOT NULL REFERENCES terms(id) ON DELETE CASCADE,
  go_term_id INTEGER NOT NULL REFERENCES terms(id) ON DELETE CASCADE,
  relation TEXT NOT NULL,
  note TEXT NOT NULL,
  PRIMARY KEY (os_term_id, go_term_id)
);

CREATE VIEW go_os_mappings AS
SELECT
  o.term AS os_term,
  o.category AS os_category,
  o.godeep_status AS godeep_status,
  g.term AS go_term,
  g.category AS go_category,
  m.relation AS relation,
  m.note AS note
FROM os_go_pair m
JOIN terms o ON o.id = m.os_term_id
JOIN terms g ON g.id = m.go_term_id;
`

func main() {
	terms := allTerms()
	rels := allRels()
	pairs := allPairs()
	if err := validate(terms, rels, pairs); err != nil {
		fmt.Fprintf(os.Stderr, "vocab: %v\n", err)
		os.Exit(1)
	}
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "vocab: %v\n", err)
		os.Exit(1)
	}
	dir := filepath.Join(root, "docs", "vocab")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "vocab: %v\n", err)
		os.Exit(1)
	}
	seed := seedSQL(terms, rels, pairs)
	if err := os.WriteFile(filepath.Join(dir, "schema.sql"), []byte(strings.TrimSpace(schemaSQL)+"\n"), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "vocab: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(dir, "seed.sql"), []byte(seed), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "vocab: %v\n", err)
		os.Exit(1)
	}
	dbPath := filepath.Join(dir, "vocab.sqlite")
	if err := os.Remove(dbPath); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "vocab: %v\n", err)
		os.Exit(1)
	}
	if err := writeDB(dbPath, terms, rels, pairs); err != nil {
		fmt.Fprintf(os.Stderr, "vocab: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %s (%d terms, %d relations, %d mappings)\n", dbPath, len(terms), len(rels), len(pairs))
	printStats(terms)
}

func repoRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := wd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found from %s", wd)
		}
		dir = parent
	}
}

func writeDB(path string, terms []term, rels []rel, pairs []pair) error {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec(schemaSQL); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ins, err := tx.Prepare(`INSERT INTO terms(id, term, domain, category, definition, godeep_mapping, godeep_status, source_refs)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	insA, err := tx.Prepare(`INSERT INTO aliases(term_id, alias) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	idOf := map[string]int{}
	for i, tm := range terms {
		id := i + 1
		if _, err := ins.Exec(id, tm.term, tm.domain, tm.category, tm.definition, tm.mapping, tm.status, tm.refs); err != nil {
			return fmt.Errorf("term %s: %w", tm.term, err)
		}
		for _, a := range tm.aliases {
			if _, err := insA.Exec(id, a); err != nil {
				return fmt.Errorf("alias %s: %w", a, err)
			}
		}
		idOf[fold(tm.term)] = id
	}
	insR, err := tx.Prepare(`INSERT INTO relations(term_id, related_term_id, kind) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, rl := range rels {
		if _, err := insR.Exec(idOf[fold(rl.from)], idOf[fold(rl.to)], rl.kind); err != nil {
			return fmt.Errorf("relation %s %s %s: %w", rl.from, rl.kind, rl.to, err)
		}
	}
	insP, err := tx.Prepare(`INSERT INTO os_go_pair(os_term_id, go_term_id, relation, note) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, pr := range pairs {
		if _, err := insP.Exec(idOf[fold(pr.os)], idOf[fold(pr.goTerm)], pr.relation, pr.note); err != nil {
			return fmt.Errorf("mapping %s/%s: %w", pr.os, pr.goTerm, err)
		}
	}
	return tx.Commit()
}

func seedSQL(terms []term, rels []rel, pairs []pair) string {
	var b strings.Builder
	b.WriteString("-- Generated by `go run ./docs/vocab/gen`. Edit the Go source, not this file.\n")
	b.WriteString("PRAGMA foreign_keys = ON;\nBEGIN;\n")
	idOf := map[string]int{}
	for i, tm := range terms {
		id := i + 1
		idOf[fold(tm.term)] = id
		fmt.Fprintf(&b, "INSERT INTO terms(id, term, domain, category, definition, godeep_mapping, godeep_status, source_refs) VALUES (%d, %s, %s, %s, %s, %s, %s, %s);\n",
			id, q(tm.term), q(tm.domain), q(tm.category), q(tm.definition), q(tm.mapping), q(tm.status), q(tm.refs))
		for _, a := range tm.aliases {
			fmt.Fprintf(&b, "INSERT INTO aliases(term_id, alias) VALUES (%d, %s);\n", id, q(a))
		}
	}
	for _, rl := range rels {
		fmt.Fprintf(&b, "INSERT INTO relations(term_id, related_term_id, kind) VALUES (%d, %d, %s);\n",
			idOf[fold(rl.from)], idOf[fold(rl.to)], q(rl.kind))
	}
	for _, pr := range pairs {
		fmt.Fprintf(&b, "INSERT INTO os_go_pair(os_term_id, go_term_id, relation, note) VALUES (%d, %d, %s, %s);\n",
			idOf[fold(pr.os)], idOf[fold(pr.goTerm)], q(pr.relation), q(pr.note))
	}
	b.WriteString("COMMIT;\n")
	return b.String()
}

func q(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func printStats(terms []term) {
	dom := map[string]int{}
	cat := map[string]int{}
	st := map[string]int{}
	for _, tm := range terms {
		dom[tm.domain]++
		cat[tm.category]++
		st[tm.status]++
	}
	fmt.Println("by domain:")
	for _, k := range []string{domOS, domGo, domBoth} {
		fmt.Printf("  %s %d\n", k, dom[k])
	}
	fmt.Println("by status:")
	for _, k := range []string{stImpl, stPart, stPlan, stNA, stMiss} {
		fmt.Printf("  %s %d\n", k, st[k])
	}
	fmt.Println("by category:")
	for k, n := range cat {
		fmt.Printf("  %s %d\n", k, n)
	}
}
