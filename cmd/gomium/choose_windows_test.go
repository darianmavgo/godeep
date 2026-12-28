package gomium

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/darianmavgo/gomium/web/content"
)

func TestChosenPaths(t *testing.T) {
	for text, want := range map[string][]string{
		"\x00\x00":                      nil,
		"C:\\ä\\a.txt\x00\x00junk":      {`C:\ä\a.txt`},
		"C:\\ä\x00a.txt\x00b c\x00\x00": {`C:\ä\a.txt`, `C:\ä\b c`},
	} {
		if got := chosenPaths(utf16.Encode([]rune(text))); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	f := string(utf16.Decode(chooserFilter(content.FileAsk{About: "Image Files", Ends: []string{"gif", "png"}})))
	if f != "Image Files (*.gif;*.png)\x00*.gif;*.png\x00All Files (*.*)\x00*.*\x00\x00" {
		t.Errorf("%q", f)
	}
}

// The system's own dialog, on a desktop that nobody sees: the names are typed
// into it, and its buttons pressed.
func TestDialog(t *testing.T) {
	user32 := syscall.NewLazyDLL("user32.dll")
	call := func(name string, a ...uintptr) uintptr { r, _, _ := user32.NewProc(name).Call(a...); return r }
	text := func(s string) uintptr { p, _ := syscall.UTF16PtrFromString(s); return uintptr(unsafe.Pointer(p)) }
	const all = 0x10000000 // GENERIC_ALL
	desk := call("CreateDesktopW", text("gomium-test"), 0, 0, 0, all, 0)
	if desk == 0 {
		t.Skip("no desktop of its own to be had")
	}
	defer call("CloseDesktop", desk)
	dir := t.TempDir()
	for _, name := range []string{"one ä.txt", "two.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		typed   string
		several bool
		press   uintptr
		save    string
		want    []string
	}{
		{filepath.Join(dir, "one ä.txt"), false, 1, "", []string{filepath.Join(dir, "one ä.txt")}},
		{`"` + filepath.Join(dir, "one ä.txt") + `" "` + filepath.Join(dir, "two.txt") + `"`, true, 1, "", []string{filepath.Join(dir, "one ä.txt"), filepath.Join(dir, "two.txt")}},
		{"", false, 2, "", nil}, // Cancel
		{filepath.Join(dir, "new"), false, 1, "a.har", []string{filepath.Join(dir, "new.har")}},
		{"", false, 1, "b ä.har", []string{filepath.Join(dir, "b ä.har")}}, // as it is proposed
		{"", false, 2, "a.har", nil},
	} {
		type answer struct {
			paths []string
			err   error
		}
		done, thread := make(chan answer, 1), make(chan uintptr, 1)
		go func() {
			runtime.LockOSThread() // and it ends with the goroutine, as it has another desktop
			if call("SetThreadDesktop", desk) == 0 {
				done <- answer{nil, errors.New("the thread stays on its desktop")}
				return
			}
			thread <- uintptr(windows.GetCurrentThreadId())
			if c.save != "" {
				path, err := askSavePath(t.Context(), 0, filepath.Join(dir, c.save))
				a := answer{err: err}
				if path != "" {
					a.paths = []string{path}
				}
				done <- a
				return
			}
			paths, err := choosePaths(t.Context(), 0, content.FileAsk{Several: c.several, About: "Custom Files", Ends: []string{"txt"}})
			done <- answer{paths, err}
		}()
		var a answer
		var id uintptr
		select {
		case id = <-thread:
		case a = <-done:
			t.Fatal(a.err)
		}
		var dialog uintptr
		found := syscall.NewCallback(func(w, _ uintptr) uintptr {
			var class [32]uint16
			call("GetClassNameW", w, uintptr(unsafe.Pointer(&class[0])), 32)
			if syscall.UTF16ToString(class[:]) == "#32770" && call("IsWindowVisible", w) != 0 {
				dialog = w
			}
			return 1
		})
		const fileName, setText, command = 0x47c, 0xc, 0x111 // cmb13, WM_SETTEXT, WM_COMMAND
		const selectText, replaceText = 0xb1, 0xc2           // EM_SETSEL, EM_REPLACESEL
		got := false
		for end := time.Now().Add(30 * time.Second); !got && time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
			if dialog = 0; call("EnumThreadWindows", id, found, 0) == 0 || dialog == 0 {
				select {
				case a = <-done:
					got = true
				default:
				}
				continue
			}
			if c.save == "" {
				call("SendDlgItemMessageW", dialog, fileName, setText, 0, text(c.typed))
			} else if edit := uintptr(0); c.typed != "" {
				call("EnumChildWindows", dialog, syscall.NewCallback(func(w, _ uintptr) uintptr {
					var class [32]uint16
					call("GetClassNameW", w, uintptr(unsafe.Pointer(&class[0])), 32)
					if call("GetDlgCtrlID", w) == 1001 && syscall.UTF16ToString(class[:]) == "Edit" { // the field with the name
						edit = w
					}
					return 1
				}), 0)
				call("SendMessageW", edit, selectText, 0, ^uintptr(0))
				call("SendMessageW", edit, replaceText, 0, text(c.typed))
			}
			call("PostMessageW", dialog, command, c.press, 0)
			select {
			case a = <-done:
				got = true
			case <-time.After(3 * time.Second):
			}
		}
		if !got {
			t.Fatalf("%q: the dialog doesn't end", c.typed)
		}
		if a.err != nil || !slices.Equal(a.paths, c.want) {
			t.Errorf("%q: %q, %v; want %q", c.typed, a.paths, a.err, c.want)
		}
	}
}

// The dialog for a folder, on a desktop that nobody sees too.
func TestFolderDialog(t *testing.T) {
	user32 := syscall.NewLazyDLL("user32.dll")
	call := func(name string, a ...uintptr) uintptr { r, _, _ := user32.NewProc(name).Call(a...); return r }
	text := func(s string) uintptr { p, _ := syscall.UTF16PtrFromString(s); return uintptr(unsafe.Pointer(p)) }
	desk := call("CreateDesktopW", text("gomium-test-folder"), 0, 0, 0, 0x10000000, 0)
	if desk == 0 {
		t.Skip("no desktop of its own to be had")
	}
	defer call("CloseDesktop", desk)
	dir := filepath.Join(t.TempDir(), "mine ä")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		press uintptr
		want  string
	}{{1, dir}, {2, ""}} {
		type answer struct {
			path string
			err  error
		}
		done, thread := make(chan answer, 1), make(chan uintptr, 1)
		go func() {
			runtime.LockOSThread()
			if call("SetThreadDesktop", desk) == 0 {
				done <- answer{"", errors.New("the thread stays on its desktop")}
				return
			}
			thread <- uintptr(windows.GetCurrentThreadId())
			path, err := folderPath(t.Context(), 0)
			done <- answer{path, err}
		}()
		var a answer
		var id, dialog, edit, button uintptr
		select {
		case id = <-thread:
		case a = <-done:
			t.Fatal(a.err)
		}
		found := syscall.NewCallback(func(w, _ uintptr) uintptr {
			var class [32]uint16
			call("GetClassNameW", w, uintptr(unsafe.Pointer(&class[0])), 32)
			if syscall.UTF16ToString(class[:]) == "#32770" && call("IsWindowVisible", w) != 0 {
				dialog = w
			}
			return 1
		})
		field := syscall.NewCallback(func(w, _ uintptr) uintptr {
			var class [32]uint16
			call("GetClassNameW", w, uintptr(unsafe.Pointer(&class[0])), 32)
			if call("GetDlgCtrlID", w) == 1152 && syscall.UTF16ToString(class[:]) == "Edit" { // the field with the name
				edit = w
			}
			if call("GetDlgCtrlID", w) == c.press && syscall.UTF16ToString(class[:]) == "Button" {
				button = w
			}
			return 1
		})
		got := false
		for end := time.Now().Add(30 * time.Second); !got && time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
			dialog, edit, button = 0, 0, 0
			call("EnumThreadWindows", id, found, 0)
			if dialog != 0 {
				if call("EnumChildWindows", dialog, field, 0); edit == 0 || button == 0 {
					continue
				}
				if c.want != "" {
					call("SendMessageW", edit, 0xb1, 0, ^uintptr(0)) // as if typed
					call("SendMessageW", edit, 0xc2, 0, text(c.want))
				}
				call("PostMessageW", button, 0xf5, 0, 0) // BM_CLICK
			}
			select {
			case a = <-done:
				got = true
			case <-time.After(3 * time.Second):
			}
		}
		if !got {
			t.Fatalf("the dialog doesn't end: %d %d %d", dialog, edit, button)
		}
		if a.err != nil || a.path != c.want {
			t.Errorf("%q, %v; want %q", a.path, a.err, c.want)
		}
	}
}
