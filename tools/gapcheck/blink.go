package main

import (
	"net/http"
	"path/filepath"
	"strings"
)

// serveBlink answers with a file of Chromium's web_tests.
func (s *server) serveBlink(w http.ResponseWriter, r *http.Request, name string) {
	if strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(s.blink, filepath.FromSlash(name)))
}
