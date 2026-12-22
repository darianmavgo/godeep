package ast

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Temporary (not committed): JSFILE=path go test -run TestZZParseFile ./pkg/web/v8/ast
func TestZZParseFile(t *testing.T) {
	path := os.Getenv("JSFILE")
	if path == "" {
		t.Skip()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Parse(string(b))
	if err == nil {
		t.Log("PARSE OK")
		return
	}
	t.Log(err)
	if m := regexp.MustCompile(`line (\d+)`).FindStringSubmatch(err.Error()); m != nil {
		n, _ := strconv.Atoi(m[1])
		lines := strings.Split(string(b), "\n")
		if n-1 < len(lines) {
			l := lines[n-1]
			t.Logf("LINE %d (%d chars): %.600s", n, len(l), l)
		}
	}
}
