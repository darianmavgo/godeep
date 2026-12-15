//go:build ignore

// Command generate rebuilds hello.wasm from guest/main.go. Run it with
// go generate godeep/apps/wasm.
package main

import (
	"fmt"
	"os"
	"os/exec"
)

func main() {
	builds := []struct{ out, pkg string }{
		{"hello.wasm", "./guest"},
		{"orbit.wasm", "./guest/orbit"},
	}
	for _, b := range builds {
		cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", b.out, b.pkg)
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", b.out, err)
			os.Exit(1)
		}
	}
}
