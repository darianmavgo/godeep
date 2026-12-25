//go:build !godeep

package main

import _ "embed"

// checkList is what to look at on the Mac after an install; checks.html is its
// page for a local server.
//
//go:embed checks.md
var checkList string
