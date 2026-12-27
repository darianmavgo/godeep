package edit

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

// GoLocation identifies a 1-based line and column in a Go source file.
type GoLocation struct {
	Path string
	Line int // 1-based
	Col  int // 1-based (byte/rune column)
}

// GoHoverInfo holds signature, documentation, and declaration location for a Go symbol.
type GoHoverInfo struct {
	Name      string
	Signature string
	Doc       string
	Location  GoLocation
	Typed     bool // true when resolved via go/types; false when resolved via AST fallback
}

// GoDefResult is returned by GoDefinition with the target location and symbol info.
type GoDefResult struct {
	Location GoLocation
	Hover    GoHoverInfo
}

// GoDefinition resolves the declaration of the Go identifier at the 1-based
// (line, col) cursor position in filePath (whose live buffer content is src).
// It uses go/types on the current package first and falls back to AST-level
// package/workspace symbol indexing so it works offline without gopls.
func GoDefinition(ctx context.Context, filePath, src string, line, col int, files []string, readFile func(string) ([]byte, error)) (GoDefResult, bool) {
	info, ok := GoHover(ctx, filePath, src, line, col, files, readFile)
	if !ok || info.Location.Path == "" || info.Location.Line <= 0 {
		return GoDefResult{}, false
	}
	return GoDefResult{
		Location: info.Location,
		Hover:    info,
	}, true
}

// GoHover resolves signature, doc comment, and declaration location for the Go
// identifier at the 1-based (line, col) cursor position in filePath.
func GoHover(ctx context.Context, filePath, src string, line, col int, files []string, readFile func(string) ([]byte, error)) (GoHoverInfo, bool) {
	if ctx != nil && ctx.Err() != nil {
		return GoHoverInfo{}, false
	}
	if filePath == "" {
		filePath = "buffer.go"
	}
	byteOff := byteOffsetForLineCol(src, line, col)

	fset := token.NewFileSet()
	curFile, _ := parser.ParseFile(fset, filePath, src, parser.ParseComments)
	if curFile == nil {
		return GoHoverInfo{}, false
	}

	ident, sel := findIdentAtOffset(fset, curFile, byteOff)
	if ident == nil {
		return GoHoverInfo{}, false
	}

	// Parse sibling .go files in the same package directory.
	pkgFiles := []*ast.File{curFile}
	pkgFileMap := map[string]*ast.File{filePath: curFile}
	curDir := path.Dir(strings.ReplaceAll(filePath, "\\", "/"))
	if readFile != nil && len(files) > 0 {
		for _, fp := range files {
			if ctx != nil && ctx.Err() != nil {
				return GoHoverInfo{}, false
			}
			norm := strings.ReplaceAll(fp, "\\", "/")
			if norm == strings.ReplaceAll(filePath, "\\", "/") {
				continue
			}
			if !strings.HasSuffix(strings.ToLower(norm), ".go") || ShouldSkipSearchPath(norm) {
				continue
			}
			if path.Dir(norm) != curDir {
				continue
			}
			data, err := readFile(fp)
			if err != nil || len(data) == 0 || len(data) > MaxSearchFileSize {
				continue
			}
			af, _ := parser.ParseFile(fset, fp, data, parser.ParseComments)
			if af != nil && af.Name != nil && curFile.Name != nil && af.Name.Name == curFile.Name.Name {
				pkgFiles = append(pkgFiles, af)
				pkgFileMap[fp] = af
			}
		}
	}

	// 1. Try go/types on the parsed package files.
	if info, ok := resolveWithTypes(fset, pkgFiles, ident); ok {
		return info, true
	}

	// 2. Fallback: AST-level resolution in current file & package.
	if info, ok := resolveWithAST(fset, curFile, pkgFiles, ident, sel); ok {
		return info, true
	}

	// 3. Fallback: workspace-wide AST search for imported/cross-package symbols.
	if readFile != nil && len(files) > 0 {
		if info, ok := resolveInWorkspace(ctx, curFile, ident, sel, curDir, files, readFile); ok {
			return info, true
		}
	}

	return GoHoverInfo{}, false
}

// resolveWithTypes runs go/types.Config.Check on pkgFiles (ignoring unresolved
// external imports so package-local types, fields, methods, and locals still
// type-check) and extracts GoHoverInfo for ident.
func resolveWithTypes(fset *token.FileSet, pkgFiles []*ast.File, ident *ast.Ident) (GoHoverInfo, bool) {
	info := &types.Info{
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	conf := types.Config{
		Error: func(error) {},
	}
	pkgName := "main"
	if len(pkgFiles) > 0 && pkgFiles[0].Name != nil {
		pkgName = pkgFiles[0].Name.Name
	}
	pkg, _ := conf.Check(pkgName, fset, pkgFiles, info)

	obj := info.Uses[ident]
	if obj == nil {
		obj = info.Defs[ident]
	}
	if obj == nil {
		return GoHoverInfo{}, false
	}

	pos := obj.Pos()
	var loc GoLocation
	if pos.IsValid() {
		p := fset.Position(pos)
		loc = GoLocation{
			Path: p.Filename,
			Line: p.Line,
			Col:  p.Column,
		}
	}

	sig := types.ObjectString(obj, func(other *types.Package) string {
		if pkg != nil && other == pkg {
			return ""
		}
		if other != nil {
			return other.Name()
		}
		return ""
	})
	doc := findDocAtPos(pkgFiles, pos)

	return GoHoverInfo{
		Name:      obj.Name(),
		Signature: sig,
		Doc:       doc,
		Location:  loc,
		Typed:     true,
	}, true
}

// resolveWithAST resolves ident using pure AST traversal of curFile and pkgFiles.
func resolveWithAST(fset *token.FileSet, curFile *ast.File, pkgFiles []*ast.File, ident *ast.Ident, sel *ast.SelectorExpr) (GoHoverInfo, bool) {
	name := ident.Name

	// If ident is not the Sel of a selector expression, check local declarations
	// inside the enclosing function first.
	if sel == nil || sel.Sel != ident {
		if info, ok := findLocalDecl(fset, curFile, ident); ok {
			return info, true
		}
	}

	// Search package-level declarations (funcs, methods, types, vars, consts, fields).
	for _, af := range pkgFiles {
		if info, ok := findPkgDecl(fset, af, name, sel != nil && sel.Sel == ident); ok {
			return info, true
		}
	}
	return GoHoverInfo{}, false
}

// resolveInWorkspace searches other .go files in the workspace for an exported
// declaration matching ident.Name, prioritizing packages imported by curFile.
func resolveInWorkspace(ctx context.Context, curFile *ast.File, ident *ast.Ident, sel *ast.SelectorExpr, curDir string, files []string, readFile func(string) ([]byte, error)) (GoHoverInfo, bool) {
	name := ident.Name
	if !ast.IsExported(name) {
		return GoHoverInfo{}, false
	}

	// Determine if sel.X matches an import in curFile.
	var wantImportSuffix string
	if sel != nil && sel.Sel == ident {
		if xIdent, ok := sel.X.(*ast.Ident); ok {
			wantImportSuffix = importPathForAlias(curFile, xIdent.Name)
		}
	}

	var priority, rest []string
	for _, fp := range files {
		norm := strings.ReplaceAll(fp, "\\", "/")
		if !strings.HasSuffix(strings.ToLower(norm), ".go") || ShouldSkipSearchPath(norm) {
			continue
		}
		if path.Dir(norm) == curDir {
			continue
		}
		if wantImportSuffix != "" && strings.HasSuffix(path.Dir(norm), "/"+wantImportSuffix) || path.Dir(norm) == wantImportSuffix {
			priority = append(priority, fp)
		} else {
			rest = append(rest, fp)
		}
	}
	sort.Strings(priority)
	sort.Strings(rest)

	candidates := append(priority, rest...)
	for _, fp := range candidates {
		if ctx != nil && ctx.Err() != nil {
			return GoHoverInfo{}, false
		}
		data, err := readFile(fp)
		if err != nil || len(data) == 0 || len(data) > MaxSearchFileSize {
			continue
		}
		// Fast pre-check before parsing.
		if !bytes.Contains(data, []byte(name)) {
			continue
		}
		fset := token.NewFileSet()
		af, _ := parser.ParseFile(fset, fp, data, parser.ParseComments)
		if af == nil {
			continue
		}
		if info, ok := findPkgDecl(fset, af, name, sel != nil && sel.Sel == ident); ok {
			return info, true
		}
	}
	return GoHoverInfo{}, false
}

func importPathForAlias(af *ast.File, alias string) string {
	for _, imp := range af.Imports {
		if imp.Path == nil {
			continue
		}
		p := strings.Trim(imp.Path.Value, `"`)
		if imp.Name != nil {
			if imp.Name.Name == alias {
				return p
			}
			continue
		}
		if path.Base(p) == alias {
			return p
		}
	}
	return ""
}

func findLocalDecl(fset *token.FileSet, af *ast.File, target *ast.Ident) (GoHoverInfo, bool) {
	targetPos := target.Pos()
	var enclosing *ast.FuncDecl
	for _, decl := range af.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		if fd.Pos() <= targetPos && targetPos <= fd.End() {
			enclosing = fd
			break
		}
	}
	if enclosing == nil {
		return GoHoverInfo{}, false
	}

	// Check receiver, parameters, and named results.
	for _, fl := range []*ast.FieldList{enclosing.Recv, enclosing.Type.Params, enclosing.Type.Results} {
		if fl == nil {
			continue
		}
		for _, field := range fl.List {
			for _, n := range field.Names {
				if n.Name == target.Name {
					p := fset.Position(n.Pos())
					return GoHoverInfo{
						Name:      n.Name,
						Signature: fmt.Sprintf("var %s %s", n.Name, formatExpr(fset, field.Type)),
						Location:  GoLocation{Path: p.Filename, Line: p.Line, Col: p.Column},
					}, true
				}
			}
		}
	}

	// Check short variable declarations and var/const specs before targetPos.
	var found GoHoverInfo
	var ok bool
	ast.Inspect(enclosing.Body, func(n ast.Node) bool {
		if n == nil || n.Pos() > targetPos {
			return false
		}
		switch s := n.(type) {
		case *ast.AssignStmt:
			if s.Tok != token.DEFINE {
				return true
			}
			for _, lhs := range s.Lhs {
				if id, isID := lhs.(*ast.Ident); isID && id.Name == target.Name {
					p := fset.Position(id.Pos())
					found = GoHoverInfo{
						Name:      id.Name,
						Signature: fmt.Sprintf("var %s", id.Name),
						Location:  GoLocation{Path: p.Filename, Line: p.Line, Col: p.Column},
					}
					ok = true
				}
			}
		case *ast.ValueSpec:
			for _, id := range s.Names {
				if id.Name == target.Name {
					p := fset.Position(id.Pos())
					sig := "var " + id.Name
					if s.Type != nil {
						sig += " " + formatExpr(fset, s.Type)
					}
					found = GoHoverInfo{
						Name:      id.Name,
						Signature: sig,
						Location:  GoLocation{Path: p.Filename, Line: p.Line, Col: p.Column},
					}
					ok = true
				}
			}
		}
		return true
	})
	return found, ok
}

func findPkgDecl(fset *token.FileSet, af *ast.File, name string, preferMember bool) (GoHoverInfo, bool) {
	var fallback GoHoverInfo
	var hasFallback bool

	for _, decl := range af.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name != nil && d.Name.Name == name {
				p := fset.Position(d.Name.Pos())
				info := GoHoverInfo{
					Name:      name,
					Signature: formatFuncSignature(fset, d),
					Doc:       cleanDoc(d.Doc),
					Location:  GoLocation{Path: p.Filename, Line: p.Line, Col: p.Column},
				}
				isMethod := d.Recv != nil && len(d.Recv.List) > 0
				if preferMember == isMethod {
					return info, true
				}
				if !hasFallback {
					fallback = info
					hasFallback = true
				}
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name != nil && s.Name.Name == name {
						p := fset.Position(s.Name.Pos())
						doc := cleanDoc(s.Doc)
						if doc == "" {
							doc = cleanDoc(d.Doc)
						}
						return GoHoverInfo{
							Name:      name,
							Signature: formatTypeSignature(fset, s),
							Doc:       doc,
							Location:  GoLocation{Path: p.Filename, Line: p.Line, Col: p.Column},
						}, true
					}
					// Check struct fields if looking for a selector member.
					if preferMember {
						if st, ok := s.Type.(*ast.StructType); ok && st.Fields != nil {
							for _, field := range st.Fields.List {
								for _, fn := range field.Names {
									if fn.Name == name {
										p := fset.Position(fn.Pos())
										return GoHoverInfo{
											Name:      name,
											Signature: fmt.Sprintf("field %s %s", name, formatExpr(fset, field.Type)),
											Doc:       cleanDoc(field.Doc),
											Location:  GoLocation{Path: p.Filename, Line: p.Line, Col: p.Column},
										}, true
									}
								}
							}
						}
					}
				case *ast.ValueSpec:
					for i, id := range s.Names {
						if id.Name == name {
							p := fset.Position(id.Pos())
							doc := cleanDoc(s.Doc)
							if doc == "" {
								doc = cleanDoc(d.Doc)
							}
							kw := "var"
							if d.Tok == token.CONST {
								kw = "const"
							}
							sig := kw + " " + name
							if s.Type != nil {
								sig += " " + formatExpr(fset, s.Type)
							} else if i < len(s.Values) {
								sig += " = " + formatExpr(fset, s.Values[i])
							}
							return GoHoverInfo{
								Name:      name,
								Signature: sig,
								Doc:       doc,
								Location:  GoLocation{Path: p.Filename, Line: p.Line, Col: p.Column},
							}, true
						}
					}
				}
			}
		}
	}
	if hasFallback {
		return fallback, true
	}
	return GoHoverInfo{}, false
}

func findDocAtPos(pkgFiles []*ast.File, pos token.Pos) string {
	if !pos.IsValid() {
		return ""
	}
	for _, af := range pkgFiles {
		for _, decl := range af.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Name != nil && d.Name.Pos() == pos {
					return cleanDoc(d.Doc)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if s.Name != nil && s.Name.Pos() == pos {
							if doc := cleanDoc(s.Doc); doc != "" {
								return doc
							}
							return cleanDoc(d.Doc)
						}
						if st, ok := s.Type.(*ast.StructType); ok && st.Fields != nil {
							for _, field := range st.Fields.List {
								for _, fn := range field.Names {
									if fn.Pos() == pos {
										return cleanDoc(field.Doc)
									}
								}
							}
						}
					case *ast.ValueSpec:
						for _, id := range s.Names {
							if id.Pos() == pos {
								if doc := cleanDoc(s.Doc); doc != "" {
									return doc
								}
								return cleanDoc(d.Doc)
							}
						}
					}
				}
			}
		}
	}
	return ""
}

func formatFuncSignature(fset *token.FileSet, fd *ast.FuncDecl) string {
	stub := &ast.FuncDecl{
		Recv: fd.Recv,
		Name: fd.Name,
		Type: fd.Type,
	}
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, stub); err != nil {
		return "func " + fd.Name.Name
	}
	return strings.TrimSpace(buf.String())
}

func formatTypeSignature(fset *token.FileSet, ts *ast.TypeSpec) string {
	switch ts.Type.(type) {
	case *ast.StructType:
		return "type " + ts.Name.Name + " struct"
	case *ast.InterfaceType:
		return "type " + ts.Name.Name + " interface"
	default:
		return "type " + ts.Name.Name + " " + formatExpr(fset, ts.Type)
	}
}

func formatExpr(fset *token.FileSet, expr ast.Expr) string {
	if expr == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, expr); err != nil {
		return ""
	}
	return strings.TrimSpace(buf.String())
}

func cleanDoc(cg *ast.CommentGroup) string {
	if cg == nil {
		return ""
	}
	text := strings.TrimSpace(cg.Text())
	if text == "" {
		return ""
	}
	// Collapse newlines into single spaces for compact status/hover display.
	lines := strings.Split(text, "\n")
	var out []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, " ")
}

// findIdentAtOffset finds the *ast.Ident (and enclosing *ast.SelectorExpr if
// ident is its Sel) covering byteOff in af.
func findIdentAtOffset(fset *token.FileSet, af *ast.File, byteOff int) (*ast.Ident, *ast.SelectorExpr) {
	tf := fset.File(af.Pos())
	if tf == nil {
		return nil, nil
	}
	if byteOff < 0 {
		byteOff = 0
	}
	if byteOff > tf.Size() {
		byteOff = tf.Size()
	}
	pos := tf.Pos(byteOff)

	var foundIdent *ast.Ident
	var foundSel *ast.SelectorExpr
	var stack []ast.Node

	ast.Inspect(af, func(n ast.Node) bool {
		if n == nil {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			return false
		}
		if pos < n.Pos() || pos > n.End() {
			return false
		}
		if id, ok := n.(*ast.Ident); ok {
			foundIdent = id
			for i := len(stack) - 1; i >= 0; i-- {
				if se, isSel := stack[i].(*ast.SelectorExpr); isSel && se.Sel == id {
					foundSel = se
					break
				}
			}
			return false
		}
		stack = append(stack, n)
		return true
	})
	return foundIdent, foundSel
}

// byteOffsetForLineCol converts a 1-based (line, runeCol) into a 0-based byte
// offset within src.
func byteOffsetForLineCol(src string, line, runeCol int) int {
	if line < 1 {
		line = 1
	}
	if runeCol < 1 {
		runeCol = 1
	}
	curLine := 1
	i := 0
	for i < len(src) && curLine < line {
		if src[i] == '\n' {
			curLine++
		}
		i++
	}
	curCol := 1
	for i < len(src) && src[i] != '\n' && curCol < runeCol {
		_, sz := utf8.DecodeRuneInString(src[i:])
		i += sz
		curCol++
	}
	return i
}

// lineColForRuneOffset converts a 0-based rune offset in src into a 1-based
// logical (line, col) pair. Using rune offsets from widget.Editor.Selection
// avoids visual line-wrap skew and works before the first Layout pass.
func lineColForRuneOffset(src string, runeOff int) (line, col int) {
	if runeOff < 0 {
		runeOff = 0
	}
	line, col = 1, 1
	n := 0
	for _, r := range src {
		if n >= runeOff {
			break
		}
		if r == '\n' {
			line++
			col = 1
		} else {
			col++
		}
		n++
	}
	return line, col
}
