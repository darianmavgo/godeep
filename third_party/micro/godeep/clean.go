package micro

import (
	"encoding/gob"
	"errors"
	"fmt"
	"github.com/micro-editor/micro/v2/internal/screen"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/micro-editor/micro/v2/internal/buffer"
	"github.com/micro-editor/micro/v2/internal/config"
	"github.com/micro-editor/micro/v2/internal/util"
)

func shouldContinue() bool {
	fmt.Fprint(stdout, "Continue [Y/n]: ")
	text, err := screen.TermReadLine()
	if err != nil {
		fmt.Fprintln(stdout, err)
		return false
	}

	text = strings.TrimRight(text, "\r\n")

	return len(text) == 0 || strings.ToLower(text)[0] == 'y'
}

// CleanConfig performs cleanup in the user's configuration directory
func CleanConfig() {
	fmt.Fprintln(stdout, "Cleaning your configuration directory at", config.ConfigDir)
	fmt.Fprintf(stdout, "Please consider backing up %s before continuing\n", config.ConfigDir)

	if !shouldContinue() {
		fmt.Fprintln(stdout, "Stopping early")
		return
	}

	fmt.Fprintln(stdout, "Cleaning default settings")

	settingsFile := filepath.Join(config.ConfigDir, "settings.json")
	err := config.WriteSettings(settingsFile)
	if err != nil {
		if errors.Is(err, util.ErrOverwrite) {
			fmt.Fprintln(stdout, err.Error())
		} else {
			fmt.Fprintln(stdout, "Error writing settings.json file: "+err.Error())
		}
	}

	// detect unused options
	var unusedOptions []string
	defaultSettings := config.DefaultAllSettings()
	for k := range config.GlobalSettings {
		if _, ok := defaultSettings[k]; !ok {
			valid := false
			for _, p := range config.Plugins {
				if strings.HasPrefix(k, p.Name+".") || k == p.Name {
					valid = true
				}
			}
			if !valid {
				unusedOptions = append(unusedOptions, k)
			}
		}
	}

	if len(unusedOptions) > 0 {
		fmt.Fprintln(stdout, "The following options are unused:")

		sort.Strings(unusedOptions)

		for _, s := range unusedOptions {
			fmt.Fprintf(stdout, "%s (value: %v)\n", s, config.GlobalSettings[s])
		}

		fmt.Fprintf(stdout, "These options will be removed from %s\n", settingsFile)

		if shouldContinue() {
			for _, s := range unusedOptions {
				delete(config.GlobalSettings, s)
			}

			err := config.OverwriteSettings(settingsFile)
			if err != nil {
				if errors.Is(err, util.ErrOverwrite) {
					fmt.Fprintln(stdout, err.Error())
				} else {
					fmt.Fprintln(stdout, "Error overwriting settings.json file: "+err.Error())
				}
			}

			fmt.Fprintln(stdout, "Removed unused options")
			fmt.Fprint(stdout, "\n\n")
		}
	}

	// detect incorrectly formatted buffer/ files
	buffersPath := filepath.Join(config.ConfigDir, "buffers")
	files, err := os.ReadDir(buffersPath)
	if err == nil {
		var badFiles []string
		var buffer buffer.SerializedBuffer
		for _, f := range files {
			fname := filepath.Join(buffersPath, f.Name())
			file, e := os.Open(fname)

			if e == nil {
				decoder := gob.NewDecoder(file)
				err = decoder.Decode(&buffer)

				if err != nil && f.Name() != "history" {
					badFiles = append(badFiles, fname)
				}
				file.Close()
			}
		}

		if len(badFiles) > 0 {
			fmt.Fprintf(stdout, "Detected %d files with an invalid format in %s\n", len(badFiles), buffersPath)
			fmt.Fprintln(stdout, "These files store cursor and undo history.")
			fmt.Fprintf(stdout, "Removing badly formatted files in %s\n", buffersPath)

			if shouldContinue() {
				removed := 0
				for _, f := range badFiles {
					err := os.Remove(f)
					if err != nil {
						fmt.Fprintln(stdout, err)
						continue
					}
					removed++
				}

				if removed == 0 {
					fmt.Fprintln(stdout, "Failed to remove files")
				} else {
					fmt.Fprintf(stdout, "Removed %d badly formatted files\n", removed)
				}
				fmt.Fprint(stdout, "\n\n")
			}
		}
	}

	// detect plugins/ directory
	plugins := filepath.Join(config.ConfigDir, "plugins")
	if stat, err := os.Stat(plugins); err == nil && stat.IsDir() {
		fmt.Fprintf(stdout, "Found directory %s\n", plugins)
		fmt.Fprintf(stdout, "Plugins should now be stored in %s\n", filepath.Join(config.ConfigDir, "plug"))
		fmt.Fprintf(stdout, "Removing %s\n", plugins)

		if shouldContinue() {
			os.RemoveAll(plugins)
		}

		fmt.Fprint(stdout, "\n\n")
	}

	fmt.Fprintln(stdout, "Done cleaning")
}
