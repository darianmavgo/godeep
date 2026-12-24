// Command nofakes fails when the repository contains fake hardware: a
// stand-in for a device, its registers, its firmware, a disk or a display,
// in tests or anywhere else (CLAUDE.md, "No fake hardware"). Web-technology
// drivers (pkg/web, apps/gomium: OAuth/OIDC, fetch, cookies, media capture)
// follow the same rule: no stand-in for the server, the network or the
// camera/microphone on the other side (docs/04-multi-agent-testing-workflow.md
// §1). make test runs it first.
//
//	go run ./tools/nofakes            report, exit 1 if anything is found
//
// What it flags:
//   - imports of mocking libraries
//   - declarations named fake*, mock*, stub*, dummy*, sim*, *Fake, *Mock,
//     *Stub, *Simulator, *Emulator
//   - types in tests whose methods implement one of godeep's hardware
//     interfaces (registers, a mailbox, a block device, a display or
//     surface, a NIC, an interrupt controller, an IOMMU, an input source,
//     a read/write in-memory disk, or an io.ReaderAt disk in fs/ tests)
//     or one of the web drivers' far-side interfaces (a cookie jar, a
//     camera/microphone MediaProvider)
//   - RoundTrip methods in tests that build their own http.Response: a
//     canned server reply instead of a real server (a RoundTripper that
//     wraps the real transport to count or log requests is fine)
//   - tests that load disk images (*.img, *.img.gz) or generate FAT/GPT
//     disk images (fat.Format, fat.NewWritable, block.MakeGPT) as a
//     stand-in disk
//   - tests that supply a synthetic DARTLookup IOMMU translation callback
//   - native tests (tests/native/) that replay saved hardware status
//     databases (machw/hardware.db/StatusConfirmed) instead of checking
//     the live boot log
//
// It also warns, without failing, of a file that imports unsafe and has no entry
// in docs/SecurityAuditLog.md.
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
	// web: canned HTTP servers and replayed recordings of the other side
	"github.com/dnaeon/go-vcr", "gopkg.in/dnaeon/go-vcr.v3", "gopkg.in/dnaeon/go-vcr.v4",
	"github.com/seborama/govcr",
}

var reFakeName = regexp.MustCompile(`^(?i:fake|mock|stub|dummy|sim(ulat)?)[A-Z_]|^(?i:fake|mock|stub|dummy)$|(Fake|Mock|Stub|Simulator|Emulator)s?$`)

// godeep's hardware interfaces: a test type with all of one's methods is
// a stand-in for that hardware.
var hwInterfaces = map[string][]string{
	"mmio.Regs":                   {"Read32", "Write32"},
	"rtkit.Mailbox":               {"Send", "Recv"},
	"block.Device":                {"BlockSize", "Blocks", "ReadBlocks"},
	"gpu.Display":                 {"Size", "NewSurface", "Show"},
	"gpu.Surface":                 {"Bounds", "Pix", "Stride", "Present"},
	"netdev.NIC":                  {"MAC", "MTU", "Send", "Recv"},
	"irq.Controller":              {"Enable", "Disable"},
	"dma.IOMMU":                   {"Map", "Unmap"},
	"input.Source":                {"Subscribe", "InputKind"},
	"disk (io.ReaderAt+WriterAt)": {"ReadAt", "WriteAt"},
	"io.ReaderAt+img":             nil, // see reImage
}

// The web drivers' far side: a test type with all of one's methods stands
// in for the browser's store or the capture hardware.
var webInterfaces = map[string][]string{
	"http.CookieJar":        {"SetCookies", "Cookies"},
	"content.MediaProvider": {"EnumerateDevices", "StreamCamera", "StreamMicrophone"},
}

var reImage = regexp.MustCompile(`"[^"]*\.img(\.gz)?"`)

// reSiteHTMLOverride matches function names or file names that replace a real
// external website (such as YouTube, Google, GitHub, Reddit, or Twitter/X)
// with hand-written synthetic Go HTML instead of rendering the real site.
var reSiteHTMLOverride = regexp.MustCompile(`(?i)(render(YouTube|Google|GitHub|Reddit|Twitter|Facebook|Instagram|Amazon)\w*(Page|HTML|Browse)|RenderBrowseHTML|youtube_browse)`)

// reExternalServiceStandIn matches string literals inside httptest servers that
// imitate real external auth or third-party provider APIs (OAuth/OIDC IdPs,
// GitHub login, Anthropic/OpenAI/Grok/Gemini APIs, Git Smart-HTTP remotes).
var reExternalServiceStandIn = regexp.MustCompile(`(?i)(/\.well-known/openid-configuration|/v1/messages|/v1/chat/completions|:streamGenerateContent|_gh_sess|user_session|response_mode=form_post|git-upload-pack|info/refs\?service=git-)`)

type finding struct {
	pos  string
	kind string
	name string
}

func Main() {
	allow := readAllow("tools/nofakes/allow.txt")
	audit := readAuditLog()
	var found []finding
	var unlogged []string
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
			if importsUnsafe(p) && !logged(p, audit) {
				unlogged = append(unlogged, filepath.ToSlash(p))
			}
		}
		return nil
	})
	sort.Slice(found, func(i, j int) bool { return found[i].pos < found[j].pos })
	for _, p := range unlogged { // a warning only
		fmt.Printf("nofakes: warning: %s imports unsafe and has no entry in %s\n", p, auditLog)
	}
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
	fmt.Println("nofakes: no fake hardware or fake web drivers")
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
	if reSiteHTMLOverride.MatchString(filepath.Base(p)) {
		out = append(out, finding{p + ":1", "site-specific fake HTML replacement", filepath.Base(p)})
	}
	for _, d := range f.Decls {
		switch dd := d.(type) {
		case *ast.FuncDecl:
			if reSiteHTMLOverride.MatchString(dd.Name.Name) && !isTestFunc(dd.Name.Name) {
				out = append(out, finding{at(dd), "site-specific fake HTML replacement", dd.Name.Name})
			}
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
	slashPath := filepath.ToSlash(p)
	isNativeTest := strings.Contains(slashPath, "tests/native/")
	isFSTest := strings.HasPrefix(slashPath, "fs/") || strings.Contains(slashPath, "/fs/")
	if isNativeTest {
		for _, im := range f.Imports {
			path, _ := strconv.Unquote(im.Path.Value)
			if path == "godeep/pkg/machw" || path == "godeep/docs/mac" {
				out = append(out, finding{at(im), "saved hardware status replayed as native test", path})
			}
		}
	}
	ifaces := map[string][]string{}
	for k, v := range hwInterfaces {
		ifaces[k] = v
	}
	if isFSTest {
		ifaces["disk (io.ReaderAt)"] = []string{"ReadAt"}
	}
	for k, v := range webInterfaces {
		ifaces[k] = v
	}
	for t, ms := range methods {
		for iface, want := range ifaces {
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
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv != nil && fd.Name.Name == "RoundTrip" && fd.Body != nil && buildsResponse(fd.Body) {
			out = append(out, finding{at(fd), "stands in for a web server (canned http.Response)", recvName(fd)})
		}
	}
	usesHTTPTest := false
	for _, im := range f.Imports {
		if path, _ := strconv.Unquote(im.Path.Value); path == "net/http/httptest" {
			usesHTTPTest = true
			break
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if reImage.MatchString(x.Value) {
					out = append(out, finding{at(x), "disk image as a stand-in disk", x.Value})
				}
				if usesHTTPTest && reExternalServiceStandIn.MatchString(x.Value) {
					out = append(out, finding{at(x), "stands in for an external service (httptest)", x.Value})
				}
				if isNativeTest && strings.Contains(x.Value, "hardware.db") {
					out = append(out, finding{at(x), "saved hardware status replayed as native test", x.Value})
				}
			}
		case *ast.CallExpr:
			if se, ok := x.Fun.(*ast.SelectorExpr); ok {
				if id, ok := se.X.(*ast.Ident); ok {
					call := id.Name + "." + se.Sel.Name
					switch call {
					case "fat.Format", "fat.NewWritable", "block.MakeGPT":
						out = append(out, finding{at(x), "generated disk image as a stand-in disk", call})
					}
				}
			}
		case *ast.AssignStmt:
			for _, lhs := range x.Lhs {
				if se, ok := lhs.(*ast.SelectorExpr); ok && se.Sel.Name == "DARTLookup" {
					out = append(out, finding{at(lhs), "stands in for DART IOMMU address translation", "DARTLookup"})
				}
			}
		case *ast.KeyValueExpr:
			if id, ok := x.Key.(*ast.Ident); ok && id.Name == "DARTLookup" {
				out = append(out, finding{at(x), "stands in for DART IOMMU address translation", "DARTLookup"})
			}
		case *ast.SelectorExpr:
			if isNativeTest && (x.Sel.Name == "StatusConfirmed" || x.Sel.Name == "HardwareDB") {
				out = append(out, finding{at(x), "saved hardware status replayed as native test", x.Sel.Name})
			}
		}
		return true
	})
	return out
}

// buildsResponse: the body makes an http.Response literal.
func buildsResponse(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if cl, ok := n.(*ast.CompositeLit); ok {
			if se, ok := cl.Type.(*ast.SelectorExpr); ok && se.Sel.Name == "Response" {
				if x, ok := se.X.(*ast.Ident); ok && x.Name == "http" {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

func recvName(fd *ast.FuncDecl) string {
	t := fd.Recv.List[0].Type
	if s, ok := t.(*ast.StarExpr); ok {
		t = s.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return "RoundTrip"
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
