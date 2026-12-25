package content

import (
	"net/http"
	"testing"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

// webkitRequestFileSystem gives files that navigator.storage doesn't show.
func TestOldFileSystem(t *testing.T) {
	got := outOf(t, `
		const out = [], call = (o, k, ...a) => new Promise((ok, bad) => o[k](...a, ok, bad));
		const fs = await call(globalThis, "webkitRequestFileSystem", TEMPORARY, 100), root = fs.root;
		const dir = await call(root, "getDirectory", "a b", { create: true }), file = await call(dir, "getFile", "../a b/./x.txt", { create: true });
		const w = await call(file, "createWriter");
		const write = (f) => new Promise((ok) => { w.onwriteend = ok; f(); });
		await write(() => w.write(new Blob(["hello world"])));
		w.seek(-5);
		await write(() => w.write(new Blob(["W"])));
		await write(() => w.truncate(8));
		out.push(file.fullPath, file.toURL().replace(location.origin, "O"), await (await call(file, "file")).text(), w.position, w.length);
		await call(root, "copyTo", dir, "c").catch((e) => out.push(e.name));
		const copy = await call(dir, "copyTo", root, "c");
		await call(dir, "remove").catch((e) => out.push(e.name));
		await call(dir, "removeRecursively");
		out.push((await call(copy.createReader(), "readEntries")).map((e) => e.fullPath).join(), (await call(globalThis, "webkitResolveLocalFileSystemURL", copy.toURL())).isDirectory);
		const top = await navigator.storage.getDirectory();
		await top.getFileHandle("t", { create: true });
		for await (const [name] of top) out.push(name);
		out.push(typeof DOMFileSystem, String(root));
		return out.join(" ");`, http.NotFound)
	if want := "/a b/x.txt filesystem:O/temporary/a%20b/x.txt hello Wo 7 8 InvalidModificationError InvalidModificationError /c/x.txt true t undefined [object DirectoryEntry]"; got != want {
		t.Errorf("the page got %q, want %q", got, want)
	}
}

func TestOldFilesCopiedAndForgotten(t *testing.T) {
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := settings.Open(vol)
	page := func() (*Page, func(...any) any) {
		p := &Page{origin: "https://a.test", store: st, ctx: t.Context()}
		return p, func(a ...any) any { return p.filesHost(a) }
	}
	_, ask := page()
	for _, a := range [][]any{{"get", "f", false, true}, {"get", "/temporary", true, true}, {"get", "/temporary/d", true, true}, {"get", "/temporary/d/f", false, true}} {
		if v := ask(a...); v != nil {
			t.Fatal(a, v)
		}
	}
	l := ask("lock", "/temporary/d/f", "old")
	ask("put", "/temporary/d/f", l, 0.0, "aGk=")
	ask("unlock", "/temporary/d/f", l)
	if v := ask("copy", "/temporary/d", "/temporary/e"); v != nil {
		t.Fatal(v)
	}
	if v := ask("copy", "/temporary/d", "/temporary/d/e"); v == nil {
		t.Error("a directory was copied into itself")
	}
	ask("remove", "", true) // navigator.storage's

	p, ask := page() // another run
	if v := ask("list", ""); v != "[]" {
		t.Errorf("the private files are %v", v)
	}
	if v, _ := ask("read", "/temporary/e/f").(string); len(v) < 4 || v[len(v)-4:] != "aGk=" {
		t.Errorf("the copy has %q", v)
	}
	p.swHub().files.forgetSite(t.Context(), st, p.storageKey())
	if v := ask("stat", "/temporary/e/f"); v != "!"+errFileGone.Error() {
		t.Errorf("a forgotten site's file: %v", v)
	}
}
