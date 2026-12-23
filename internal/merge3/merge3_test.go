package merge3

import (
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMerge(t *testing.T) {
	for _, c := range []struct {
		name, base, ours, theirs, want string
		conflicts                      int
	}{
		{"apart", "1\n2\n3\n4\n5\n", "one\n2\n3\n4\n5\n", "1\n2\n3\n4\nfive\n", "one\n2\n3\n4\nfive\n", 0},
		{"same edit", "1\n2\n3\n", "1\nx\n3\n", "1\nx\n3\n", "1\nx\n3\n", 0},
		{"same edit and another", "1\n2\n3\n4\n", "1\nx\n3\n4\n", "1\nx\n3\ny\n", "1\nx\n3\ny\n", 0},
		{"delete and edit apart", "1\n2\n3\n4\n", "2\n3\n4\n", "1\n2\n3\nx\n", "2\n3\nx\n", 0},
		{"conflict", "1\n2\n3\n", "1\na\n3\n", "1\nb\n3\n", "1\n<<<<<<< us\na\n=======\nb\n>>>>>>> them\n3\n", 1},
		{"both append", "1\n", "1\na\n", "1\nb\n", "1\n<<<<<<< us\na\n=======\nb\n>>>>>>> them\n", 1},
		{"no newline at the end", "1", "a", "b", "<<<<<<< us\na\n=======\nb\n>>>>>>> them\n", 1},
		{"CRLF", "1\r\n", "a\r\n", "b\r\n", "<<<<<<< us\r\na\r\n=======\r\nb\r\n>>>>>>> them\r\n", 1},
		{"from nothing", "", "a\n", "a\n", "a\n", 0},
	} {
		got, n := Merge([]byte(c.base), []byte(c.ours), []byte(c.theirs), Labels{"us", "them"})
		if string(got) != c.want || n != c.conflicts {
			t.Errorf("%s: %d conflicts, %q; want %d, %q", c.name, n, got, c.conflicts, c.want)
		}
	}
}

// apply rebuilds b from a and the hunks.
func apply(a, b []int, hs []hunk) (out []int) {
	at := 0
	for _, h := range hs {
		out = append(append(out, a[at:h.a0]...), b[h.b0:h.b1]...)
		at = h.a1
	}
	return append(out, a[at:]...)
}

func lcs(a, b []int) int {
	row := make([]int, len(b)+1)
	for _, x := range a {
		diag := 0
		for j, y := range b {
			up := row[j+1]
			if x == y {
				row[j+1] = diag + 1
			} else {
				row[j+1] = max(up, row[j])
			}
			diag = up
		}
	}
	return row[len(b)]
}

func TestDiffIsShortest(t *testing.T) {
	r := rand.New(rand.NewSource(rand.Int63()))
	for range 3000 {
		a, b := make([]int, r.Intn(14)), make([]int, r.Intn(14))
		for i := range a {
			a[i] = r.Intn(4)
		}
		for i := range b {
			b[i] = r.Intn(4)
		}
		hs := diff(a, b)
		if got := apply(a, b, hs); !slices.Equal(got, b) {
			t.Fatalf("diff(%v, %v) = %v gives %v", a, b, hs, got)
		}
		size := 0
		for _, h := range hs {
			size += h.a1 - h.a0 + h.b1 - h.b0
		}
		if want := len(a) + len(b) - 2*lcs(a, b); size != want {
			t.Fatalf("diff(%v, %v) = %v: %d edits, want %d", a, b, hs, size, want)
		}
	}
}

// Merges of random edits, compared with the installed git's.
func TestMergeLikeGit(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git here")
	}
	r := rand.New(rand.NewSource(rand.Int63()))
	dir := t.TempDir()
	edit := func(ls []string) string {
		ls = slices.Clone(ls)
		for range 1 + r.Intn(3) {
			i := r.Intn(len(ls))
			switch r.Intn(3) {
			case 0:
				ls[i] = "edit" + string(rune('a'+r.Intn(26))) + "\n"
			case 1:
				ls = slices.Insert(ls, i, "new"+string(rune('a'+r.Intn(26)))+"\n")
			default:
				ls = slices.Delete(ls, i, i+1)
			}
		}
		return strings.Join(ls, "")
	}
	same, clean, wrong := 0, 0, 0
	const n = 60
	for range n {
		ls := make([]string, 12+r.Intn(30))
		for i := range ls {
			ls[i] = string(rune('a'+r.Intn(26))) + string(rune('a'+r.Intn(26))) + "\n"
		}
		texts := []string{edit(ls), strings.Join(ls, ""), edit(ls)} // git's order
		var files []string
		for i, s := range texts {
			f := filepath.Join(dir, string(rune('0'+i)))
			if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		want, err := exec.Command(git, "merge-file", "-p", "-q", "-L", "us", "-L", "base", "-L", "them", files[0], files[1], files[2]).Output()
		gitClean := err == nil
		got, conflicts := Merge([]byte(texts[1]), []byte(texts[0]), []byte(texts[2]), Labels{"us", "them"})
		if string(got) == string(want) {
			same++
		}
		if gitClean {
			clean++
		}
		if gitClean != (conflicts == 0) || gitClean && string(got) != string(want) {
			wrong++
			t.Errorf("base %q\nours %q\ntheirs %q\ngot (%d conflicts) %q\ngit (clean: %v) %q", texts[1], texts[0], texts[2], conflicts, got, gitClean, want)
		}
	}
	t.Logf("%d merges: %d identical to git's, %d clean in git, %d decided differently", n, same, clean, wrong)
}
