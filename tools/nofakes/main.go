// Command nofakes fails when the repository contains fake hardware: a
// stand-in for a device, its registers, its firmware, a disk or a display,
// in tests or anywhere else (CLAUDE.md, "No fake hardware"). make test runs
// it first.
//
//	go run ./tools/nofakes            report, exit 1 if anything is found
//
// What it flags:
//   - imports of mocking libraries
//   - declarations named fake*, mock*, stub*, dummy*, sim*, *Fake, *Mock,
//     *Stub, *Simulator, *Emulator
//   - types in tests whose methods implement one of godeep's hardware
//     interfaces (registers, a mailbox, a block device, a display or
//     surface, a NIC, an interrupt controller, an IOMMU, an input source)
//   - tests that load disk images (*.img, *.img.gz) as a stand-in disk
//
// A finding that isn't hardware (a software double of a software service)
// goes in tools/nofakes/allow.txt with the reason; the skill no-fakes says
// how to decide.
package nofakes

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var mockingLibraries = []string{
	"github.com/golang/mock", "go.uber.org/mock", "github.com/stretchr/testify/mock",
	"github.com/vektra/mockery", "github.com/DATA-DOG/go-sqlmock", "github.com/jarcoal/httpmock",
	"github.com/h2non/gock", "github.com/maxbrunsfeld/counterfeiter",
}

var reFakeName = regexp.MustCompile(`^(?i:fake|mock|stub|dummy|sim(ulat)?)[A-Z_]|^(?i:fake|mock|stub|dummy)$|(Fake|Mock|Stub|Simulator|Emulator)s?$`)

// godeep's hardware interfaces: a test type with all of one's methods is
// a stand-in for that hardware.
var hwInterfaces = map[string][]string{
	"mmio.Regs":       {"Read32", "Write32"},
	"rtkit.Mailbox":   {"Send", "Recv"},
	"block.Device":    {"BlockSize", "Blocks", "ReadBlocks"},
	"gpu.Display":     {"Size", "NewSurface", "Show"},
	"gpu.Surface":     {"Bounds", "Pix", "Stride", "Present"},
	"netdev.NIC":      {"MAC", "MTU", "Send", "Recv"},
	"irq.Controller":  {"Enable", "Disable"},
	"dma.IOMMU":       {"Map", "Unmap"},
	"input.Source":    {"Subscribe", "InputKind"},
	"io.ReaderAt+img": nil, // see reImage
}

var reImage = regexp.MustCompile(`"[^"]*\.img(\.gz)?"`)

type finding struct {
	pos  string
	kind string
	name string
}

func Main() {
	allow := readAllow("tools/nofakes/allow.txt")
	var found []finding
	filepath.Walk(".", func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			switch info.Name() {
			case "goos-godeep-goarch-arm64", ".git", "bin", "vendor", "node_modules", "testdata", "windows-app":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(p, ".go") {
			found = append(found, scan(p)...)
		}
		return nil
	})
	sort.Slice(found, func(i, j int) bool { return found[i].pos < found[j].pos })
	bad := 0
	for _, f := range found {
		file := filepath.ToSlash(f.pos[:strings.Index(f.pos, ":")])
		if allow[file+":"+f.name] {
			continue
		}
		bad++
		fmt.Printf("%s: %s: %s\n", f.pos, f.kind, f.name)
	}
	if bad > 0 {
		fmt.Printf("nofakes: %d fake hardware finding(s). Delete them and test on real hardware (Parallels or the Mac), and say what's untested in the docs and logs; a software-only double goes in tools/nofakes/allow.txt with its reason (CLAUDE.md, \"No fake hardware\")\n", bad)
		os.Exit(1)
	}
	fmt.Println("nofakes: no fake hardware")
}

func scan(p string) []finding {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, p, nil, 0)
	if err != nil {
		return nil
	}
	test := strings.HasSuffix(p, "_test.go")
	var out []finding
	at := func(n ast.Node) string { return fmt.Sprintf("%s:%d", p, fset.Position(n.Pos()).Line) }
	for _, im := range f.Imports {
		path, _ := strconv.Unquote(im.Path.Value)
		for _, m := range mockingLibraries {
			if path == m || strings.HasPrefix(path, m+"/") {
				out = append(out, finding{at(im), "mocking library", path})
			}
		}
	}
	methods := map[string]map[string]bool{}
	typePos := map[string]ast.Node{}
	for _, d := range f.Decls {
		switch dd := d.(type) {
		case *ast.FuncDecl:
			if dd.Recv != nil && len(dd.Recv.List) > 0 {
				t := dd.Recv.List[0].Type
				if s, ok := t.(*ast.StarExpr); ok {
					t = s.X
				}
				if id, ok := t.(*ast.Ident); ok {
					if methods[id.Name] == nil {
						methods[id.Name] = map[string]bool{}
					}
					methods[id.Name][dd.Name.Name] = true
				}
				continue
			}
			if reFakeName.MatchString(dd.Name.Name) && !isTestFunc(dd.Name.Name) {
				out = append(out, finding{at(dd), "fake by name", dd.Name.Name})
			}
		case *ast.GenDecl:
			for _, s := range dd.Specs {
				switch ss := s.(type) {
				case *ast.TypeSpec:
					typePos[ss.Name.Name] = ss
					if reFakeName.MatchString(ss.Name.Name) {
						out = append(out, finding{at(ss), "fake by name", ss.Name.Name})
					}
				case *ast.ValueSpec:
					for _, id := range ss.Names {
						if reFakeName.MatchString(id.Name) {
							out = append(out, finding{at(id), "fake by name", id.Name})
						}
					}
				}
			}
		}
	}
	if !test {
		return out
	}
	for t, ms := range methods {
		for iface, want := range hwInterfaces {
			if len(want) == 0 {
				continue
			}
			all := true
			for _, m := range want {
				all = all && ms[m]
			}
			if all && typePos[t] != nil {
				out = append(out, finding{at(typePos[t]), "stands in for " + iface, t})
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if bl, ok := n.(*ast.BasicLit); ok && bl.Kind == token.STRING && reImage.MatchString(bl.Value) {
			out = append(out, finding{at(bl), "disk image as a stand-in disk", bl.Value})
		}
		return true
	})
	return out
}

// isTestFunc: a test's name describes what it checks ("...CatchesFakes").
func isTestFunc(name string) bool {
	for _, p := range []string{"Test", "Benchmark", "Fuzz", "Example"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// readAllow reads "path:Name  # reason" lines; a line without a reason is
// ignored, so every exception says why it isn't hardware.
func readAllow(path string) map[string]bool {
	out := map[string]bool{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		entry, reason, ok := strings.Cut(l, "#")
		if !ok || strings.TrimSpace(reason) == "" {
			continue
		}
		out[strings.TrimSpace(entry)] = true
	}
	return out
}
