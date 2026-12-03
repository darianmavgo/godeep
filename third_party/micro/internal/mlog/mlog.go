// Package mlog is micro's debug log. godeep: micro used the standard
// logger and redirected it, which in one address space would silence
// every other program's log; this logger is micro's own.
package mlog

import (
	"fmt"
	"log"
	"io"
)

var l = log.New(io.Discard, "", log.LstdFlags)

func SetOutput(w io.Writer)          { l.SetOutput(w) }
func Println(v ...any)               { l.Println(v...) }
func Printf(format string, v ...any) { l.Printf(format, v...) }

// Fatal and Fatalf report like Println: a program in godeep must not exit
// the machine.
func Fatal(v ...any)                 { l.Println(v...); panic(fmt.Sprint(v...)) }
func Fatalf(format string, v ...any) { panic(fmt.Sprintf(format, v...)) }
