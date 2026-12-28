package js

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The files of the prelude share the names of __internal: a second function with a name
// silently takes the place of the first, for all that call it. These are replaced on
// purpose, by a later file or in one of the branches of an if.
var setTwice = strings.Fields(`__across __canvasContext __clicked __dispatchError __eventParent __eventPath __inField __inShadow
	__leaving __loadFires __loaded __looks __markStarted __markup __readyState __sent __setCurrentScript __violation __wrap`)

func TestPreludeNames(t *testing.T) {
	files, err := filepath.Glob("prelude/*.js")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	sets := regexp.MustCompile(`(?m)define\(_int, "(\w+)"|^ *_int\.(\w+) = `)
	at := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range sets.FindAllStringSubmatch(string(b), -1) {
			name := m[1] + m[2]
			if was := at[name]; was != "" && !slices.Contains(setTwice, name) {
				t.Errorf("_int.%s of %s takes the place of the one in %s", name, filepath.Base(f), was)
			}
			at[name] = filepath.Base(f)
		}
	}
}
