package content

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

// testManifests are those of testdata/manifests.txt, with what Chromium 162 said of
// each: the answers of Page.getAppManifest, getInstallabilityErrors and getAppId for
// /dir/page.html?N of http://127.0.0.1:1, whose manifest was /dir/m.json?N.
func testManifests(t *testing.T) (names, texts []string, answers [][]string) {
	parts := func(file string) (l [][2]string) {
		b, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range strings.Split("\n"+strings.ReplaceAll(string(b), "\r\n", "\n"), "\n=== ")[1:] {
			name, text, _ := strings.Cut(s, "\n")
			l = append(l, [2]string{name, text})
		}
		return l
	}
	said := parts("manifests-chromium.txt")
	for i, m := range parts("manifests.txt") {
		if said[i][0] != m[0] {
			t.Fatalf("%q is where %q should be", said[i][0], m[0])
		}
		names, texts = append(names, m[0]), append(texts, m[1])
		answers = append(answers, strings.Split(strings.TrimSpace(said[i][1]), "\n"))
	}
	return names, texts, answers
}

func TestReadManifestAsInChromium(t *testing.T) {
	const site = "http://127.0.0.1:1/dir/"
	names, texts, answers := testManifests(t)
	for i, text := range texts {
		n := strconv.Itoa(i)
		doc, at := parseAddress(site+"page.html?"+n, nil), parseAddress(site+"m.json?"+n, nil)
		a := &ManifestAnswer{URL: at.String()}
		a.read([]byte(text), "", at, doc)
		got, _ := json.Marshal(a.Protocol())
		var is, want map[string]any
		if err := json.Unmarshal(got, &is); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(answers[i][0]), &want); err != nil {
			t.Fatal(err)
		}
		if _, ok := is["data"]; ok {
			delete(is, "data")
			is["hasData"] = true
		}
		for _, k := range []string{"errors", "manifest", "parsed", "url", "hasData"} {
			g, _ := json.Marshal(is[k])
			w, _ := json.Marshal(want[k])
			if string(g) != string(w) {
				t.Errorf("%s: %s\n got %s\nwant %s", names[i], k, g, w)
			}
		}
	}
}
