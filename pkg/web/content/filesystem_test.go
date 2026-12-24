package content

import (
	"net/http"
	"testing"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

// A site's private files are there for its scripts, and after a restart.
func TestSiteFiles(t *testing.T) {
	got := outOf(t, `
		const out = [], root = await navigator.storage.getDirectory();
		const dir = await root.getDirectoryHandle("notes", { create: true }), file = await dir.getFileHandle("a.txt", { create: true });
		const w = await file.createWritable();
		await dir.removeEntry("a.txt").catch((e) => out.push(e.name));
		await w.write("hello world");
		await w.write({ type: "write", position: 6, data: new Uint8Array([88]) });
		await w.truncate(9);
		await w.close();
		const f = await file.getFile();
		out.push(await f.text(), f.type, (await root.resolve(file)).join());
		await file.move(root, "b.txt");
		for await (const [name, h] of root) out.push(name + ":" + h.kind);
		await file.getFile(); await dir.getFileHandle("a.txt").catch((e) => out.push(e.name));
		await dir.getFileHandle("../b").catch((e) => out.push(e.name));
		const same = structuredClone(file);
		out.push(await same.isSameEntry(file), typeof FileSystemSyncAccessHandle);
		return out.join(" ");`, http.NotFound)
	if want := "NoModificationAllowedError hello Xor text/plain notes,a.txt b.txt:file notes:directory NotFoundError TypeError true undefined"; got != want {
		t.Errorf("the page got %q, want %q", got, want)
	}
}

func TestSiteFilesKept(t *testing.T) {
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
	p, ask := page()
	for _, a := range [][]any{{"get", "d", true, true}, {"get", "d/f", false, true}, {"get", "d/g", false, true}} {
		if v := ask(a...); v != nil {
			t.Fatal(a, v)
		}
	}
	l := ask("lock", "d/f", "readwrite")
	if v := ask("lock", "d/f", "siloed"); v != "!"+errFileLocked.Error() {
		t.Errorf("a second lock: %v", v)
	}
	ask("put", "d/f", l, 2.0, "aGk=") // hi
	ask("truncate", "d/f", l, 3.0)
	ask("truncate", "d/f", l, 4.0)
	if v := ask("at", "d/f", l, 0.0, 9.0); v != "AABoAA==" {
		t.Errorf("the open file has %v", v)
	}
	if v := ask("truncate", "d/f", l, 1e15); v != "!"+errFilesFull.Error() {
		t.Errorf("too long: %v", v)
	}
	p.swHub().files.leave(p)
	ask("move", "d", "e")
	ask("remove", "e/g", false)

	_, ask = page() // another run
	if v := ask("list", ""); v != `[["e",true]]` {
		t.Errorf("the root has %v", v)
	}
	if v := ask("list", "e"); v != `[["f",false]]` {
		t.Errorf("the directory has %v", v)
	}
	if v, _ := ask("read", "e/f").(string); len(v) < 9 || v[len(v)-9:] != " AABoAA==" {
		t.Errorf("the file has %v", v)
	}
}
