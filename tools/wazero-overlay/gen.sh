#!/bin/sh
# Stage a lightweight local copy of github.com/tetratelabs/wazero in bin/wazero
# with GOOS=godeep ARM64 JIT support patched into internal/platform, and write
# bin/go.godeep.mod referencing it. Keeps go.mod untouched and avoids vendoring
# wazero's 70+ MB test suite into Git.
set -eu
out_dir="bin/wazero"
mod_out="bin/go.godeep.mod"
wdir="$(go list -m -f '{{.Dir}}' github.com/tetratelabs/wazero)"
here="$(cd "$(dirname "$0")" && pwd)"

rm -rf "$out_dir"
mkdir -p "$out_dir"
# Copy everything except the huge integration_test and site/examples dirs.
(cd "$wdir" && tar cf - --exclude='internal/integration_test' --exclude='site' --exclude='examples' --exclude='cmd' .) | (cd "$out_dir" && tar xf -)
chmod -R u+w "$out_dir"
cp "$here/platform.go.txt" "$out_dir/internal/platform/platform.go"
cp "$here/mmap_unsupported.go.txt" "$out_dir/internal/platform/mmap_unsupported.go"

{
  cat go.mod
  printf '\nreplace github.com/tetratelabs/wazero => ./bin/wazero\n'
} > "$mod_out"
cp go.sum bin/go.godeep.sum
