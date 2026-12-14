// Package cap3dassets embeds the generated GoDeep 3D Capability SQLite database
// so bare-metal GoDeep (agx demo) renders the exact same SQLite-fed 3D model
// as docs/capability3d/godeep_capability_3d.html without external files.
package cap3dassets

import _ "embed"

// SQLite is the generated docs/capability3d/godeep_capability_3d.sqlite database.
//
//go:embed godeep_capability_3d.sqlite
var SQLite []byte
