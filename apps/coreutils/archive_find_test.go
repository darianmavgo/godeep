package coreutils

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"strings"
	"testing"

	"godeep/kernel/proc"
)

func TestFindNameAndType(t *testing.T) {
	ctx, p, out, ram := testCtxAndProc(t, []string{"/ram/tree", "-name", "*.go", "-type", "f"}, "")
	_ = ram.Mkdir("tree")
	_ = ram.Mkdir("tree/sub")
	_ = ram.WriteFile("tree/a.go", []byte("package a"))
	_ = ram.WriteFile("tree/b.txt", []byte("hello"))
	_ = ram.WriteFile("tree/sub/c.go", []byte("package c"))

	if err := findProg(ctx, p); err != nil {
		t.Fatalf("find -name *.go -type f: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "/ram/tree/a.go\n") || !strings.Contains(got, "/ram/tree/sub/c.go\n") || strings.Contains(got, "b.txt") {
		t.Fatalf("unexpected find output:\n%s", got)
	}

	out.Reset()
	p.Args = []string{"/ram/tree", "-type", "d"}
	if err := findProg(ctx, p); err != nil {
		t.Fatalf("find -type d: %v", err)
	}
	wantDirs := "/ram/tree\n/ram/tree/sub\n"
	if out.String() != wantDirs {
		t.Fatalf("got %q, want %q", out.String(), wantDirs)
	}
}

func TestZipRecursive(t *testing.T) {
	ctx, p, _, ram := testCtxAndProc(t, []string{"-r", "out.zip", "pkg"}, "")
	_ = ram.Mkdir("pkg")
	_ = ram.Mkdir("pkg/sub")
	_ = ram.WriteFile("pkg/hello.txt", []byte("hello zip"))
	_ = ram.WriteFile("pkg/sub/data.bin", []byte("123456"))

	if err := zipProg(ctx, p); err != nil {
		t.Fatalf("zip -r: %v", err)
	}
	raw, err := fs.ReadFile(ram, "out.zip")
	if err != nil {
		t.Fatalf("read out.zip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	files := make(map[string]string)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(b)
	}
	if files["pkg/hello.txt"] != "hello zip" {
		t.Fatalf("pkg/hello.txt = %q", files["pkg/hello.txt"])
	}
	if files["pkg/sub/data.bin"] != "123456" {
		t.Fatalf("pkg/sub/data.bin = %q", files["pkg/sub/data.bin"])
	}
}

func TestTarCreateListExtractGzip(t *testing.T) {
	ctx, p, out, ram := testCtxAndProc(t, []string{"-czf", "bundle.tar.gz", "src"}, "")
	_ = ram.Mkdir("src")
	_ = ram.Mkdir("src/nested")
	_ = ram.WriteFile("src/readme.md", []byte("# godeep\n"))
	_ = ram.WriteFile("src/nested/val.txt", []byte("42"))

	if err := tarProg(ctx, p); err != nil {
		t.Fatalf("tar -czf: %v", err)
	}

	// List entries with -tzf.
	out.Reset()
	p.Args = []string{"-tzf", "bundle.tar.gz"}
	if err := tarProg(ctx, p); err != nil {
		t.Fatalf("tar -tzf: %v", err)
	}
	listed := out.String()
	if !strings.Contains(listed, "src/readme.md\n") || !strings.Contains(listed, "src/nested/val.txt\n") {
		t.Fatalf("unexpected tar -tzf output:\n%s", listed)
	}

	// Extract into /ram/out with -xzf.
	_ = ram.Mkdir("out")
	out.Reset()
	p.Dir = "/ram/out"
	p.Args = []string{"-xzf", "/ram/bundle.tar.gz"}
	if err := tarProg(ctx, p); err != nil {
		t.Fatalf("tar -xzf: %v", err)
	}
	gotReadme, err := fs.ReadFile(ram, "out/src/readme.md")
	if err != nil || string(gotReadme) != "# godeep\n" {
		t.Fatalf("extracted readme.md: %q err=%v", gotReadme, err)
	}
	gotVal, err := fs.ReadFile(ram, "out/src/nested/val.txt")
	if err != nil || string(gotVal) != "42" {
		t.Fatalf("extracted val.txt: %q err=%v", gotVal, err)
	}
}

func TestTarRejectsTraversal(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "../escape.txt", Mode: 0644, Size: 4})
	_, _ = tw.Write([]byte("nope"))
	_ = tw.Close()

	ctx, _, out, ram := testCtxAndProc(t, nil, "")
	_ = ram.Mkdir("box")
	p := &proc.Proc{
		Args:   []string{"-x"},
		Dir:    "/ram/box",
		Stdin:  bytes.NewReader(buf.Bytes()),
		Stdout: out,
	}
	if err := tarProg(ctx, p); err == nil || !strings.Contains(err.Error(), "unsafe path") {
		t.Fatalf("expected unsafe path error, got %v", err)
	}
}
