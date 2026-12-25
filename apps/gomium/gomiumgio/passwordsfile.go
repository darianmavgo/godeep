package gomiumgio

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"

	"godeep/pkg/settings"
)

// Passwords as a CSV file, as Chromium 162 reads and writes them
// (components/password_manager/core/browser/import and export). Such a file
// shows them to everybody who can read it.

const (
	importBytes  = 1000 * 1024 // the largest file
	importRows   = 3000
	importFields = 100
	importLong   = 1000 // of a password, a user name and a note
	importURL    = 2048
)

// What can be wrong with a row, in Chromium's words.
const (
	rowUnread     = "" // only counted
	rowNoPassword = "A password is required"
	rowPassword   = "Password is more than 1000 characters"
	rowUser       = "Username is more than 1000 characters"
	rowNote       = "Note is more than 1000 characters"
	rowNoURL      = "A URL is required"
	rowBadURL     = "URL format should be https://www.example.com"
	rowURL        = "URL is more than 2048 characters"
)

var (
	errImportSize  = errors.New("Can't import passwords. The file size should be less than 1 MB.")
	errImportMany  = fmt.Errorf("Can't import passwords. You can only import up to %d passwords at a time.", importRows)
	errImportShape = errors.New("not a list of passwords")
)

// passwordFile is a file that is being imported.
type passwordFile struct {
	Name, Path string // Path "": it can't be deleted
	add, over  []settings.WebLogin
	Conflicts  []settings.WebLogin // the user has these with other passwords
	Failed     []failedRow
	Imported   int
}

func (*passwordFile) String() string { return "passwords" }

type failedRow struct{ Site, User, Why string }

// readPasswords reads a file, and compares it with what is saved.
func readPasswords(data []byte, saved []settings.WebLogin) (*passwordFile, error) {
	if len(data) > importBytes {
		return nil, errImportSize
	}
	rest := strings.TrimPrefix(string(data), "\ufeff")
	head, ok := csvFields(csvLine(&rest))
	if !ok {
		return nil, errImportShape
	}
	at := map[string]int{}
	rank := len(noteColumns)
	for i, name := range head {
		name = strings.ToLower(strings.TrimSpace(name))
		if label := passwordColumns[name]; label != "" {
			if _, twice := at[label]; twice {
				return nil, errImportShape
			}
			at[label] = i
		} else if n := slices.Index(noteColumns, name); n >= 0 && n < rank {
			at["note"], rank = i, n
		}
	}
	for _, label := range []string{"url", "username", "password"} {
		if _, ok := at[label]; !ok {
			return nil, errImportShape
		}
	}
	f := &passwordFile{}
	rows := 0
	for rest != "" {
		line := strings.TrimLeft(csvLine(&rest), "\r \t")
		if line == "" {
			continue
		}
		if rows++; rows > importRows {
			return nil, errImportMany
		}
		fields, ok := csvFields(line)
		get := func(label string) string {
			if i, has := at[label]; ok && has && i < len(fields) {
				return fields[i]
			}
			return ""
		}
		f.take(get("url"), get("username"), get("password"), get("note"), ok, saved)
	}
	return f, nil
}

// take puts a row where it belongs.
func (f *passwordFile) take(at, user, password, note string, read bool, saved []settings.WebLogin) {
	origin, why := importOrigin(at)
	switch {
	case !read:
		why = rowUnread
	case password == "":
		why = rowNoPassword
	case len(password) > importLong:
		why = rowPassword
	case len(user) > importLong:
		why = rowUser
	case len(note) > importLong:
		why = rowNote
	case why == "":
		l := settings.WebLogin{Note: note}
		l.Origin, l.Username, l.Password = origin, user, password
		if why = f.compare(l, saved); why == "" {
			return
		}
	}
	f.Failed = append(f.Failed, failedRow{at, user, why})
}

// compare finds out what to do with l, and returns what is wrong with it.
func (f *passwordFile) compare(l settings.WebLogin, saved []settings.WebLogin) string {
	i := slices.IndexFunc(saved, func(s settings.WebLogin) bool {
		return s.Origin == l.Origin && s.Username == strings.TrimSpace(l.Username)
	})
	if i < 0 {
		f.add = append(f.add, l)
		f.Imported++
		return ""
	}
	if s := saved[i]; s.Password != l.Password {
		l.Note = "" // the one that is there stays
		f.Conflicts = append(f.Conflicts, l)
		return ""
	} else if l.Note != "" && !strings.Contains(s.Note, l.Note) {
		if s.Note != "" {
			l.Note = s.Note + "\n" + l.Note
		}
		if len(utf16.Encode([]rune(l.Note))) > importLong {
			return rowNote
		}
		f.over = append(f.over, l)
	}
	f.Imported++
	return ""
}

// chosen is all that is to be saved, with those of the conflicts that the person
// wants.
func (f *passwordFile) chosen(replace []int) []settings.WebLogin {
	all := slices.Concat(f.add, f.over)
	for _, i := range replace {
		if i >= 0 && i < len(f.Conflicts) {
			all = append(all, f.Conflicts[i])
			f.Imported++
		}
	}
	return all
}

// importOrigin is the origin of a row's address, or what is wrong with it.
func importOrigin(at string) (origin, why string) {
	at = strings.TrimSpace(at)
	if at == "" {
		return "", rowNoURL
	}
	u, err := url.Parse(at)
	if err != nil || u.Host == "" || !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return "", rowBadURL
	}
	if len(at) > importURL {
		return "", rowURL
	}
	return siteOrigin(u), ""
}

// siteOrigin is u's origin as pages have it: without the port that goes without
// saying.
func siteOrigin(u *url.URL) string {
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	host = strings.TrimSuffix(host, map[string]string{"http": ":80", "https": ":443"}[scheme])
	return scheme + "://" + strings.TrimSuffix(host, ":")
}

var (
	passwordColumns = map[string]string{
		"url": "url", "website": "url", "origin": "url", "hostname": "url", "login_uri": "url",
		"username": "username", "user": "username", "login": "username", "account": "username", "login_username": "username",
		"password": "password", "login_password": "password",
	}
	noteColumns = []string{"note", "notes", "comment", "comments"} // the first of them counts
)

// csvLine takes a row off rest. One can go over several lines, in quotes.
func csvLine(rest *string) string {
	s, quoted := *rest, false
	for i := range len(s) {
		switch {
		case s[i] == '"':
			quoted = !quoted
		case s[i] == '\n' && !quoted:
			*rest = s[i+1:]
			return strings.TrimSuffix(s[:i], "\r")
		}
	}
	*rest = ""
	return s
}

// csvFields are those of a row, or false if it isn't one.
func csvFields(row string) (out []string, ok bool) {
	for more := true; more; {
		if len(out) == importFields {
			return nil, false
		}
		if !strings.HasPrefix(row, `"`) {
			var field string
			field, row, more = strings.Cut(row, ",")
			out = append(out, field)
			continue
		}
		var b strings.Builder
		i := 1
		for {
			n := strings.IndexByte(row[i:], '"')
			if n < 0 {
				return nil, false // no end
			}
			b.WriteString(row[i : i+n])
			if i += n + 1; i == len(row) || row[i] != '"' {
				break
			}
			b.WriteByte('"')
			i++
		}
		if out = append(out, b.String()); i == len(row) {
			break
		}
		if row[i] != ',' {
			return nil, false
		}
		row = row[i+1:]
	}
	return out, true
}

// writePasswords is the file with all of them.
func writePasswords(all []settings.WebLogin, newline string) []byte {
	rows := make([][]string, 0, len(all))
	for _, l := range all {
		if l.Password == "" {
			continue // encrypted by another computer
		}
		name := l.Origin
		if u, err := url.Parse(l.Origin); err == nil {
			name = u.Hostname()
		}
		rows = append(rows, []string{name, l.Origin + "/", l.Username, l.Password, l.Note})
	}
	slices.SortFunc(rows, slices.Compare[[]string])
	var b strings.Builder
	for _, row := range slices.Insert(rows, 0, []string{"name", "url", "username", "password", "note"}) {
		for i, s := range row {
			if i > 0 {
				b.WriteByte(',')
			}
			if strings.ContainsAny(s, "\r\n\",") {
				s = `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
			}
			b.WriteString(s)
		}
		b.WriteString(newline)
	}
	return []byte(b.String())
}
