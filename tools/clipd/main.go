// Command clipd bridges the macOS clipboard (pbcopy/pbpaste) over HTTP for
// godeep running in Parallels Desktop.
//
// Usage:
//
//	go run ./tools/clipd [-addr :5641]
//
// Endpoints:
//
//	GET  /clip  -> returns current macOS clipboard (pbpaste)
//	POST /clip  -> sets macOS clipboard (pbcopy)
package clipd

import (
	"flag"
	"io"
	"log"
	"net/http"
	"os/exec"
)

func Main() {
	addr := flag.String("addr", "0.0.0.0:5641", "listen address for Parallels guest")
	flag.Parse()

	mux := http.NewServeMux()
	mux.HandleFunc("/clip", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			out, err := exec.Command("pbpaste").Output()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write(out)
		case http.MethodPost, http.MethodPut:
			body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			cmd := exec.Command("pbcopy")
			stdin, err := cmd.StdinPipe()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if err := cmd.Start(); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			_, _ = stdin.Write(body)
			_ = stdin.Close()
			if err := cmd.Wait(); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	log.Printf("clipd listening on %s (macOS pbcopy/pbpaste bridge)", *addr)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}
