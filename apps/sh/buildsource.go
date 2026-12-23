package sh

import (
	"io/fs"
	"path"
	"strings"

	"godeep/fs/joinfs"
	"godeep/internal/kernelbuild"
)

// goForkSrc is the Go library's source in a godeep checkout.
const goForkSrc = "goos-godeep-goarch-arm64/src"

// checkoutParts is a checkout (dir in vol) laid out as the archive from make
// toolchain-sync is, root and godeep, with what git doesn't have taken from
// that archive: the modules (vendor), and keys, firmware and generated files.
func checkoutParts(archive, vol fs.FS, dir string) ([]joinfs.Part, error) {
	list, err := fs.ReadFile(archive, kernelbuild.ExtrasFile)
	if err != nil {
		return nil, err
	}
	parts := []joinfs.Part{
		{At: "root", FS: archive, Name: "root"},
		{At: "root/src", FS: vol, Name: path.Join(dir, goForkSrc)},
		{At: "godeep", FS: vol, Name: dir},
		{At: "godeep/vendor", FS: archive, Name: "godeep/vendor"},
	}
	for _, name := range strings.Fields(string(list)) {
		in, ok := strings.CutPrefix(name, "godeep/")
		if !ok {
			in = goForkSrc + "/" + strings.TrimPrefix(name, "root/src/")
		}
		if _, err := fs.Stat(vol, path.Join(dir, in)); err == nil {
			continue // git has it by now
		}
		parts = append(parts, joinfs.Part{At: name, FS: archive, Name: name})
	}
	return parts, nil
}

// isGodeepSource reports whether dir in vol holds the godeep module.
func isGodeepSource(vol fs.FS, dir string) bool {
	b, err := fs.ReadFile(vol, path.Join(dir, "go.mod"))
	first, _, _ := strings.Cut(string(b), "\n")
	return err == nil && strings.TrimSpace(first) == "module godeep"
}
