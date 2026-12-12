# OS and Go vocabulary

A SQLite database of operating-system terms and Go terms, with a column for how this repository implements, approximates, or declines each one. The definitions are grounded in the tree as of the native status in [`docs/mac/NativeMac.md`](../mac/NativeMac.md) (2026-12-05) and in [`docs/os/Layout.md`](../os/Layout.md). A row is not a claim that the Mac and Parallels are at the same point: the `godeep_mapping` text says which board, when it matters.

Where the Go standard library or a known pure-Go library could carry a fundamental this kernel does not yet: [`docs/GoOSOpportunities.md`](../GoOSOpportunities.md).

## Files

| File | Role |
|---|---|
| `gen/*.go` | Source. Edit terms here. |
| `schema.sql` | Generated DDL. |
| `seed.sql` | Generated inserts, for review without a database browser. |
| `vocab.sqlite` | Generated database. |

Regenerate all three outputs from the repo root:

```sh
go run ./docs/vocab/gen
```

`go test ./docs/vocab/gen` checks that every term has a definition, a mapping, a known status, and that relations and mappings point at real terms. It does not rebuild the database.

## Schema

- `terms` — one row per term: `domain` (`os`, `go`, `both`), `category`, `definition`, `godeep_mapping`, `godeep_status`, `source_refs`.
- `aliases` — other names for the same term.
- `relations` — `term_id`, `related_term_id`, `kind` (`replaces`, `implements`, `part_of`, `contrasts`, `requires`, `uses`). Read it as "this term *kind* that term".
- `os_go_pair` — the storage for a classic OS term paired with a Go term.
- `go_os_mappings` — the readable view of that pair (`os_term`, `go_term`, `relation`, `note`, `godeep_status`).

`godeep_status` is one of `implemented`, `partial`, `planned`, `not applicable`, `missing`. `not applicable` means the design declines the mechanism. `missing` means it is absent and is not a stated rejection. `planned` is used only when a doc names the work and the code is not there yet.

## Queries

```sh
sqlite3 docs/vocab/vocab.sqlite
```

Counts:

```sql
SELECT domain, COUNT(*) FROM terms GROUP BY domain;
SELECT category, COUNT(*) FROM terms GROUP BY category ORDER BY 2 DESC;
SELECT godeep_status, COUNT(*) FROM terms GROUP BY godeep_status ORDER BY 2 DESC;
```

What is still open, by category:

```sql
SELECT category, term, godeep_status
FROM terms
WHERE godeep_status IN ('missing', 'partial', 'planned')
  AND domain IN ('os', 'both')
ORDER BY category, godeep_status, term;
```

How a classic idea is realized:

```sql
SELECT os_term, go_term, relation, note, godeep_status
FROM go_os_mappings
WHERE os_term = 'process';
```

Follow a word through aliases and relations:

```sql
SELECT t.term, t.godeep_status, t.godeep_mapping
FROM terms t
LEFT JOIN aliases a ON a.term_id = t.id
WHERE t.term = 'DMA' OR a.alias = 'DMA';

SELECT t.term, r.kind, u.term AS related
FROM relations r
JOIN terms t ON t.id = r.term_id
JOIN terms u ON u.id = r.related_term_id
WHERE t.term = 'process'
ORDER BY r.kind, u.term;
```
