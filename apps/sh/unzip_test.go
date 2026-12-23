package sh

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

type zipEntry struct {
	name, body string
	mode       fs.FileMode
}

func makeZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(e.name, "/") {
			if _, err := f.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func unzipEnv(t *testing.T, data []byte) (Env, *memfs.FS, *bytes.Buffer) {
	t.Helper()
	ram := memfs.New("ram")
	ns := vfs.New(t.Context(), nil)
	ns.Mount("ram", ram)
	if err := ram.WriteFile("a.zip", data); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	return Env{FS: ns, Sh: NewState(), Out: out, Cwd: "/ram"}, ram, out
}

func wantFile(t *testing.T, ram *memfs.FS, name, want string) {
	t.Helper()
	got, err := fs.ReadFile(ram, name)
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v; want %q", name, got, err, want)
	}
}

func TestUnzip(t *testing.T) {
	big := strings.Repeat("godeep ", 50000)
	data := makeZip(t, zipEntry{name: "top.txt", body: "top"}, zipEntry{name: "empty/"},
		zipEntry{name: "d/e/deep.txt", body: big}, zipEntry{name: "d/..dots.txt", body: "dots"})

	t.Run("into a new folder", func(t *testing.T) {
		env, ram, _ := unzipEnv(t, data)
		if err := runLine(t.Context(), env, nil, "unzip /ram/a.zip -d /ram/new/out"); err != nil {
			t.Fatal(err)
		}
		wantFile(t, ram, "new/out/top.txt", "top")
		wantFile(t, ram, "new/out/d/e/deep.txt", big)
		wantFile(t, ram, "new/out/d/..dots.txt", "dots")
		if fi, err := fs.Stat(ram, "new/out/empty"); err != nil || !fi.IsDir() {
			t.Fatalf("empty folder: %v", err)
		}
	})
	t.Run("into the current folder", func(t *testing.T) {
		env, ram, _ := unzipEnv(t, data)
		if err := runLine(t.Context(), env, nil, "unzip a.zip"); err != nil {
			t.Fatal(err)
		}
		wantFile(t, ram, "top.txt", "top")
	})
	t.Run("list only", func(t *testing.T) {
		env, ram, out := unzipEnv(t, data)
		if err := runLine(t.Context(), env, nil, "unzip -l a.zip"); err != nil {
			t.Fatal(err)
		}
		if s := out.String(); !strings.Contains(s, "d/e/deep.txt") || !strings.Contains(s, "350000") {
			t.Fatalf("list: %q", s)
		}
		if _, err := fs.Stat(ram, "top.txt"); err == nil {
			t.Fatal("-l wrote a file")
		}
	})
	t.Run("existing file", func(t *testing.T) {
		env, ram, _ := unzipEnv(t, data)
		if err := ram.WriteFile("top.txt", []byte("mine, and longer")); err != nil {
			t.Fatal(err)
		}
		if err := unzip(t.Context(), env, nil, []string{"a.zip"}); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("err = %v, want fs.ErrExist", err)
		}
		wantFile(t, ram, "top.txt", "mine, and longer")
		if err := runLine(t.Context(), env, nil, "unzip -o a.zip"); err != nil {
			t.Fatal(err)
		}
		wantFile(t, ram, "top.txt", "top")
	})
}

func TestUnzipRefusesUnsafeEntries(t *testing.T) {
	for _, bad := range []zipEntry{
		{name: "../evil.txt", body: "x"},
		{name: "a/../../evil.txt", body: "x"},
		{name: "/evil.txt", body: "x"},
		{name: `..\evil.txt`, body: "x"},
		{name: "C:/evil.txt", body: "x"},
		{name: "link", body: "/ram/secret", mode: fs.ModeSymlink | 0o777},
	} {
		t.Run(bad.name, func(t *testing.T) {
			env, ram, _ := unzipEnv(t, makeZip(t, zipEntry{name: "good.txt", body: "g"}, bad))
			if err := unzip(t.Context(), env, nil, []string{"a.zip", "-d", "out"}); err == nil || !strings.Contains(err.Error(), "archive") {
				t.Fatalf("unsafe entry: err = %v", err)
			}
			for _, p := range []string{"evil.txt", "out/evil.txt", "out/link", "out/good.txt"} {
				if _, err := fs.Stat(ram, p); err == nil {
					t.Errorf("%s was written; nothing should be", p)
				}
			}
		})
	}
}

func TestUnzipErrors(t *testing.T) {
	data := makeZip(t, zipEntry{name: "top.txt", body: "top"})
	for _, args := range [][]string{nil, {"a.zip", "-d"}, {"-x", "a.zip"}, {"a.zip", "b.zip"}, {"missing.zip"}} {
		env, _, _ := unzipEnv(t, data)
		if err := unzip(t.Context(), env, nil, args); err == nil {
			t.Errorf("unzip %q: no error", args)
		}
	}
	env, _, _ := unzipEnv(t, []byte("this is not a zip"))
	if err := unzip(t.Context(), env, nil, []string{"a.zip"}); err == nil {
		t.Error("not a zip: no error")
	}

	// A flipped data byte must fail the checksum and leave no broken file.
	var stored bytes.Buffer
	w := zip.NewWriter(&stored)
	f, _ := w.CreateHeader(&zip.FileHeader{Name: "sum.txt", Method: zip.Store})
	_, _ = f.Write([]byte("checksummed"))
	_ = w.Close()
	broken := bytes.Replace(stored.Bytes(), []byte("checksummed"), []byte("checksummeD"), 1)
	env, ram, _ := unzipEnv(t, broken)
	if err := unzip(t.Context(), env, nil, []string{"a.zip"}); !errors.Is(err, zip.ErrChecksum) {
		t.Errorf("err = %v, want zip.ErrChecksum", err)
	}
	if _, err := fs.Stat(ram, "sum.txt"); err == nil {
		t.Error("broken file left behind")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	env, ram, _ = unzipEnv(t, data)
	if err := unzip(ctx, env, nil, []string{"a.zip"}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v", err)
	}
	if _, err := fs.Stat(ram, "top.txt"); err == nil {
		t.Error("cancelled unzip wrote a file")
	}
}
