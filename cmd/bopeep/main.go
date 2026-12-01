// Command bopeep tracks Claude Code sessions in Herdr tabs.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/itochan/bopeep/internal/hook"
	"github.com/itochan/bopeep/internal/paths"
)

const usage = `usage: bopeep <command>

commands:
` + "\thook <Event>\trecord a Claude Code hook event (reads JSON on stdin)\n" +
	"\thooks\t\tprint the settings.json snippet that installs the hooks\n"

func main() {
	os.Exit(run(os.Args, os.Stdin, os.Stdout, os.Stderr))
}

// run dispatches on args[1] and returns the process exit code.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[1] {
	case "hook":
		if len(args) < 3 {
			_, _ = fmt.Fprint(stderr, "bopeep: hook requires an event name\n\n"+usage)
			return 2
		}
		env := hook.Env{Getenv: os.Getenv, Now: time.Now, StateDir: paths.StateDir(os.Getenv)}
		return hook.Run(args[2], stdin, stdout, env)
	case "hooks":
		return runHooks(stdout, stderr)
	}
	_, _ = fmt.Fprintf(stderr, "bopeep: unknown command %q\n\n%s", args[1], usage)
	return 2
}

func runHooks(stdout, stderr io.Writer) int {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "bopeep: resolve executable: %v\n", err)
		return 1
	}
	out, err := hook.Settings(exe)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "bopeep: %v\n", err)
		return 1
	}
	_, _ = stdout.Write(out)
	return 0
}
