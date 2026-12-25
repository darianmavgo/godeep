package gomiumgio

import (
	"fmt"
	"strings"
	"testing"

	"godeep/pkg/settings"
)

func madeLogin(origin, user, password, note string) settings.WebLogin {
	l := settings.WebLogin{Note: note}
	l.Origin, l.Username, l.Password = origin, user, password
	return l
}

func TestReadPasswords(t *testing.T) {
	saved := []settings.WebLogin{
		madeLogin("https://same.test", "ann", "made-up-1", "here"),
		madeLogin("https://other.test", "ann", "made-up-2", ""),
		madeLogin("https://full.test", "ann", "made-up-3", strings.Repeat("n", 990)),
	}
	long := strings.Repeat("x", 1001)
	file := "\ufeffName, URL ,Login,PASSWORD,comments,Note\r\n" +
		"a,https://New.test:443/in?x=1,bob,\"made,up\"\"4\",no,\"two\nlines\"\r\n" +
		"\r\n  \t\r\n" +
		"b,https://same.test/,ann,made-up-1,,more\n" +
		"c,https://other.test,ann,made-up-5,,\n" +
		"d,https://full.test,ann,made-up-3,,a longer one\n" +
		"e,https://x.test,ann,,,\n" +
		"f,https://x.test,ann," + long + ",,\n" +
		"g,https://x.test," + long + ",p,,\n" +
		"h,https://x.test,ann,p,," + long + "\n" +
		"i,,ann,p,,\n" +
		"j,x.test,ann,p,,\n" +
		"k,https://x.test/" + strings.Repeat("y", 2048) + ",ann,p,,\n" +
		"l,\"https://x.test\"z,ann,p,,\n" +
		"m,http://[::1]:8080/,,p"
	f, err := readPasswords([]byte(file), saved)
	if err != nil {
		t.Fatal(err)
	}
	show := func(all []settings.WebLogin) (out string) {
		for _, l := range all {
			out += fmt.Sprintf("%s %s %s %q|", l.Origin, l.Username, l.Password, l.Note)
		}
		return out
	}
	if got := show(f.add); got != `https://new.test bob made,up"4 "two\nlines"|http://[::1]:8080  p ""|` {
		t.Errorf("new: %s", got)
	}
	if got := show(f.over); got != `https://same.test ann made-up-1 "here\nmore"|` {
		t.Errorf("with a longer note: %s", got)
	}
	if got := show(f.Conflicts); got != `https://other.test ann made-up-5 ""|` {
		t.Errorf("conflicts: %s", got)
	}
	var why []string
	for _, r := range f.Failed {
		why = append(why, r.Why)
	}
	if got, want := strings.Join(why, "|"), strings.Join([]string{rowNote, rowNoPassword, rowPassword, rowUser, rowNote, rowNoURL, rowBadURL, rowURL, rowUnread}, "|"); got != want {
		t.Errorf("failed: %s, want %s", got, want)
	}
	if n := len(f.chosen([]int{0, 5})); n != 4 || f.Imported != 4 {
		t.Errorf("%d to save, %d imported", n, f.Imported)
	}

	for text, want := range map[string]error{
		"": errImportShape, "url,username\n": errImportShape, "url,website,username,password\n": errImportShape, "\"url,username,password\n": errImportShape,
		"url,username,password\n" + strings.Repeat("https://a.test,a,b\n", 3001): errImportMany,
		"url,username,password\n" + strings.Repeat("\n", importBytes):            errImportSize,
	} {
		if _, err := readPasswords([]byte(text), nil); err != want {
			t.Errorf("%.40q: %v", text, err)
		}
	}
	if f, err := readPasswords([]byte("url,username,password\n"+strings.Repeat("https://a.test,a,b\n", 3000)), nil); err != nil || f.Imported != 3000 {
		t.Error("3000 of them:", err)
	}
}

func TestWritePasswords(t *testing.T) {
	all := []settings.WebLogin{madeLogin("https://b.test:8443", "ann", "made-up-1", ""), madeLogin("https://a.test", "bob", `made,"up`, "two\nlines"), madeLogin("https://a.test", "", "made-up-3", "")}
	got := string(writePasswords(all, "\r\n"))
	want := "name,url,username,password,note\r\na.test,https://a.test/,,made-up-3,\r\na.test,https://a.test/,bob,\"made,\"\"up\",\"two\nlines\"\r\nb.test,https://b.test:8443/,ann,made-up-1,\r\n"
	if got != want {
		t.Errorf("it is\n%s\nwant\n%s", got, want)
	}
	f, err := readPasswords([]byte(got), nil)
	if err != nil || len(f.add) != 3 || f.add[1].Password != all[1].Password || f.add[1].Note != all[1].Note || f.add[2].Origin != all[0].Origin {
		t.Error("it doesn't come back:", err)
	}
}

func FuzzReadPasswords(f *testing.F) {
	f.Add("url,username,password,note\nhttps://a.test,a,\"b\"\"\",c\n")
	f.Fuzz(func(t *testing.T, s string) {
		file, err := readPasswords([]byte(s), nil)
		if err != nil {
			return
		}
		out := writePasswords(file.add, "\n")
		if len(out) > importBytes {
			return
		}
		again, err := readPasswords(out, nil)
		if err != nil || len(again.add) != len(file.add) {
			t.Fatalf("%d logins come back as another number: %v", len(file.add), err)
		}
	})
}
