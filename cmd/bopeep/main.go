// Command bopeep tracks Claude Code sessions in Herdr tabs.
package main

import (
	"fmt"
	"io"
	"os"
)

const usage = `usage: bopeep <command>

There are no commands yet.
`

func main() {
	os.Exit(run(os.Args, os.Stderr))
}

// run dispatches on args[1] and returns the process exit code.
func run(args []string, stderr io.Writer) int {
	if len(args) < 2 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	_, _ = fmt.Fprintf(stderr, "bopeep: unknown command %q\n\n%s", args[1], usage)
	return 2
}
