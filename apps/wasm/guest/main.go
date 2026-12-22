// Command hello is the example WASI program godeep runs inside wazero.
// It is not part of the kernel image. Rebuild the module stored in
// godeep.db with:
//
//	go generate godeep/apps/wasm
//
// which compiles this file with GOOS=wasip1 GOARCH=wasm.
package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	msg := "hello from wasm"
	if len(os.Args) > 1 {
		msg += " " + strings.Join(os.Args[1:], " ")
	}
	fmt.Println(msg)
}
