// Command devtoolsfrontend packs the developer tools' own page out of a build of
// Chromium, as Chromium packs it into its resources, for pkg/web/devtools:
//
//	go run ./tools/devtoolsfrontend CHROMIUM/src/out/Default pkg/web/devtools/frontend.zip
//
// Beside it goes overlay.js.br, the script that draws over the page that is inspected.
//
// The files are not changed. Their licenses go in too, as LICENSES.txt. That
// has those of libraries packed inside others as well: what Chromium has a text of,
// and what more-licenses.txt here says of the rest.
package main

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/andybalholm/brotli"
)

const (
	built = "gen/third_party/devtools-frontend/src/front_end"
	// source is where the texts of the licenses are, from the build's directory.
	source  = "../../third_party/devtools-frontend/src"
	overlay = "resources/inspector_overlay/main.js"
	header  = 8 // of a .compressed file: a mark of two bytes and the size
)

//go:embed more-licenses.txt
var more []byte

func main() {
	log.SetFlags(0)
	if len(os.Args) != 3 {
		log.Fatal("usage: devtoolsfrontend BUILD OUT.zip")
	}
	if err := pack(os.Args[1], os.Args[2]); err != nil {
		log.Fatal("devtoolsfrontend: ", err)
	}
}

func pack(build, out string) error {
	names, err := listed(filepath.Join(build, built, "devtools_resources.grd"))
	if err != nil {
		return err
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	put := func(name string, data []byte) error {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
		if err == nil {
			_, err = w.Write(data)
		}
		return err
	}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(build, built, filepath.FromSlash(name)))
		if err != nil {
			return err
		}
		if plain, ok := strings.CutSuffix(name, ".compressed"); ok {
			data = data[min(header, len(data)):]
			if _, err := io.Copy(io.Discard, brotli.NewReader(bytes.NewReader(data))); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			name = plain + ".br"
		}
		if err := put(name, data); err != nil {
			return err
		}
	}
	text, err := licenses(filepath.Join(build, source))
	if err != nil {
		return err
	}
	small, err := squeezed(text)
	if err != nil {
		return err
	}
	if err := put("LICENSES.txt.br", small); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	fmt.Printf("%d files, %d bytes\n", len(names)+1, b.Len())
	if err := os.WriteFile(out, b.Bytes(), 0o644); err != nil {
		return err
	}
	script, err := os.ReadFile(filepath.Join(build, filepath.FromSlash(overlay)))
	if err != nil {
		return err
	}
	if small, err = squeezed(script); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(filepath.Dir(out), "overlay.js.br"), small, 0o644)
}

func squeezed(text []byte) ([]byte, error) {
	var b bytes.Buffer
	w := brotli.NewWriterLevel(&b, brotli.BestCompression)
	if _, err := w.Write(text); err != nil {
		return nil, err
	}
	err := w.Close()
	return b.Bytes(), err
}

// listed is the files that the resource list at path names, without those for tests.
func listed(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var names []string
	for d := xml.NewDecoder(f); ; {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		e, ok := t.(xml.StartElement)
		if !ok || e.Name.Local != "include" {
			continue
		}
		for _, a := range e.Attr {
			if a.Name.Local == "file" && !strings.HasPrefix(a.Value, "$") && !strings.HasPrefix(a.Value, "Tests.js") && !strings.HasPrefix(a.Value, "legacy_test_runner/") {
				names = append(names, a.Value)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// licenses is the texts of all licenses under src, each with the name of its part.
func licenses(src string) ([]byte, error) {
	var b bytes.Buffer
	add := func(part, path string) error {
		text, err := os.ReadFile(path)
		if err == nil {
			fmt.Fprintf(&b, "==== %s ====\n\n%s\n\n", part, bytes.TrimSpace(text))
		}
		return err
	}
	if err := add("devtools-frontend", filepath.Join(src, "LICENSE")); err != nil {
		return nil, err
	}
	third := filepath.Join(src, "front_end", "third_party")
	dirs, err := os.ReadDir(third)
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		var err error
		for _, name := range []string{"LICENSE", "package/LICENSE", "package/LICENSE.md"} {
			if err = add(d.Name(), filepath.Join(third, d.Name(), filepath.FromSlash(name))); err == nil {
				break
			}
		}
		if err != nil {
			return nil, fmt.Errorf("no license of %s: %w", d.Name(), err)
		}
		inside, err := filepath.Glob(filepath.Join(third, d.Name(), "third_party", "*", "LICENSE"))
		if err != nil {
			return nil, err
		}
		for _, path := range inside {
			if err := add(filepath.Base(filepath.Dir(path))+" (in "+d.Name()+")", path); err != nil {
				return nil, err
			}
		}
	}
	if err := add("libraries in lighthouse", filepath.Join(third, "lighthouse", "LIGHTHOUSE_MCP_BUNDLE_THIRD_PARTY_NOTICES")); err != nil {
		return nil, err
	}
	b.Write(more)
	return b.Bytes(), nil
}
