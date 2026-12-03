package screen

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// TermOut and TermReadLine replace stdout and stdin for TermMessage and
// TermPrompt when a program embeds micro (godeep).
var (
	TermOut      io.Writer
	TermReadLine func() (string, error)
)

func termOut() io.Writer {
	if TermOut != nil {
		return TermOut
	}
	return os.Stdout
}

func termReadLine() (string, error) {
	if TermReadLine != nil {
		return TermReadLine()
	}
	return bufio.NewReader(os.Stdin).ReadString('\n')
}

// TermMessage sends a message to the user in the terminal. This usually occurs before
// micro has been fully initialized -- ie if there is an error in the syntax highlighting
// regular expressions
// The function must be called when the Screen is not initialized
// This will write the message, and wait for the user
// to press and key to continue
func TermMessage(msg ...any) {
	screenb := TempFini()

	fmt.Fprintln(termOut(), msg...)
	fmt.Fprint(termOut(), "\nPress enter to continue")
	termReadLine()

	TempStart(screenb)
}

// TermPrompt prints a prompt and requests the user for a response
// The result is matched against a list of options and the index of
// the match is returned
// If wait is true, the prompt re-prompts until a valid option is
// chosen, otherwise if wait is false, -1 is returned for no match
func TermPrompt(prompt string, options []string, wait bool) int {
	screenb := TempFini()

	idx := -1
	// same behavior as do { ... } while (wait && idx == -1)
	for ok := true; ok; ok = wait && idx == -1 {
		fmt.Fprint(termOut(), prompt)
		resp, err := termReadLine()
		if err != nil {
			break
		}
		resp = strings.TrimSpace(resp)

		for i, opt := range options {
			if resp == opt {
				idx = i
			}
		}

		if wait && idx == -1 {
			fmt.Fprintln(termOut(), "\nInvalid choice.")
		}
	}

	TempStart(screenb)

	return idx
}

// TermError sends an error to the user in the terminal. Like TermMessage except formatted
// as an error
func TermError(filename string, lineNum int, err string) {
	TermMessage(filename + ", " + strconv.Itoa(lineNum) + ": " + err)
}
