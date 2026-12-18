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
