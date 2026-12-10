package ctxtmpl

import "os"

func readOS(name string) ([]byte, error) { return os.ReadFile(name) }
