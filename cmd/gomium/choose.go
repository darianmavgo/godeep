package gomium

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/darianmavgo/gomium/web/content"
)

// chosenMost is how much of files a page can have at once: they are in memory.
const chosenMost = 1 << 30

// chooseFiles opens the system's own dialog over the window owner.
func chooseFiles(ctx context.Context, owner uintptr, ask content.FileAsk) ([]content.ChosenFile, error) {
	paths, err := choosePaths(ctx, owner, ask)
	if err != nil {
		return nil, err
	}
	return readChosen(paths)
}

func readChosen(paths []string) (out []content.ChosenFile, err error) {
	size := int64(0)
	for _, path := range paths {
		st, err := os.Stat(path)
		if err != nil {
			return nil, errors.New("a chosen file can't be read")
		}
		if !st.Mode().IsRegular() {
			continue
		}
		if size += st.Size(); size > chosenMost {
			return nil, fmt.Errorf("the chosen files have more than %d MB", chosenMost>>20)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, errors.New("a chosen file can't be read") // the page is told no path
		}
		out = append(out, content.ChosenFile{Name: filepath.Base(path), Modified: st.ModTime().UnixMilli(), Data: data, Path: path})
	}
	return out, nil
}

// askSavePath has the person say in the system's own dialog where a file goes: path, which
// is in the folder for downloads if it has none.
func askSavePath(ctx context.Context, owner uintptr, path string) (string, error) {
	if !filepath.IsAbs(path) {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, "Downloads", path)
		}
	}
	return savePath(ctx, owner, path)
}

// askSaveTool is that dialog of a system that has a program for it.
func askSaveTool(ctx context.Context, path string) (string, error) {
	cmd := exec.CommandContext(ctx, "zenity", "--file-selection", "--save", "--filename="+path)
	if runtime.GOOS == "darwin" {
		cmd = exec.CommandContext(ctx, "osascript", "-e", `on run argv
return POSIX path of (choose file name default name (item 2 of argv) default location (POSIX file (item 1 of argv)))
end run`, filepath.Dir(path), filepath.Base(path))
	}
	out, err := cmd.Output()
	if ended := (*exec.ExitError)(nil); errors.As(err, &ended) {
		return "", nil // they changed their mind
	}
	if err != nil {
		return "", errors.New("no dialog to save files with: " + err.Error())
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

// askFolderTool has the person choose a folder there.
func askFolderTool(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "zenity", "--file-selection", "--directory")
	if runtime.GOOS == "darwin" {
		cmd = exec.CommandContext(ctx, "osascript", "-e", "return POSIX path of (choose folder)")
	}
	out, err := cmd.Output()
	if ended := (*exec.ExitError)(nil); errors.As(err, &ended) {
		return "", nil // they changed their mind
	}
	if err != nil {
		return "", errors.New("no dialog to choose a folder with: " + err.Error())
	}
	return filepath.Clean(strings.TrimSuffix(string(out), "\n")), nil
}

// askTool is the dialog of a system that has a program for it: AppleScript's on
// a Mac, zenity's elsewhere.
func askTool(ctx context.Context, ask content.FileAsk) ([]string, error) {
	cmd := exec.CommandContext(ctx, "zenity", "--file-selection", "--separator=\n")
	if ask.Several {
		cmd.Args = append(cmd.Args, "--multiple")
	}
	if len(ask.Ends) > 0 {
		cmd.Args = append(cmd.Args, "--file-filter="+ask.About+" | *."+strings.Join(ask.Ends, " *."), "--file-filter=All Files | *")
	}
	if runtime.GOOS == "darwin" {
		kinds := ""
		if len(ask.Ends) > 0 {
			kinds = ` of type (items 1 thru -1 of argv)`
		}
		script := `on run argv
set l to choose file` + kinds + ` with multiple selections allowed
set out to ""
repeat with f in l
set out to out & POSIX path of f & linefeed
end repeat
return out
end run`
		if !ask.Several {
			script = "on run argv\nreturn POSIX path of (choose file" + kinds + ")\nend run"
		}
		cmd = exec.CommandContext(ctx, "osascript", append([]string{"-e", script}, ask.Ends...)...)
	}
	out, err := cmd.Output()
	if ended := (*exec.ExitError)(nil); errors.As(err, &ended) {
		return nil, nil // they changed their mind
	}
	if err != nil {
		return nil, errors.New("no dialog to choose files with: " + err.Error())
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' }), nil
}
