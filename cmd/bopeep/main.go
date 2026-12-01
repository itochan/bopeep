// Command bopeep tracks Claude Code sessions in Herdr tabs.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/itochan/bopeep/internal/hook"
	"github.com/itochan/bopeep/internal/paths"
	"github.com/itochan/bopeep/internal/report"
)

const usage = `usage: bopeep <command>

commands:
` + "\thook <Event>\trecord a Claude Code hook event (reads JSON on stdin)\n" +
	"\thooks\t\tprint the settings.json snippet that installs the hooks\n" +
	"\ttitle <text>\treport what this session is doing\n" +
	"\task <text>\treport a question for the human\n" +
	"\twait --on <who> <text>\treport that the next move is someone else's\n" +
	"\tlink <ref>\treport the PR or issue (URL or owner/repo#N) this session is tied to\n"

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
	case "title", "ask", "wait", "link":
		return runReport(args[1], args[2:], stderr)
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

// runReport handles the self-report commands. Unlike the hook, failures are
// shown to the caller and exit 1.
func runReport(cmd string, args []string, stderr io.Writer) int {
	env := hook.Env{Getenv: os.Getenv, Now: time.Now, StateDir: paths.StateDir(os.Getenv)}
	if err := dispatchReport(cmd, args, env); err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	return 0
}

func dispatchReport(cmd string, args []string, env hook.Env) error {
	switch cmd {
	case "link":
		if len(args) != 1 {
			return errors.New("bopeep: link requires exactly one argument")
		}
		return report.Link(env, args[0])
	case "wait":
		fs := flag.NewFlagSet("wait", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		on := fs.String("on", "", "who the next move belongs to")
		if err := fs.Parse(args); err != nil {
			return fmt.Errorf("bopeep: wait: %w", err)
		}
		text := strings.TrimSpace(strings.Join(fs.Args(), " "))
		if *on == "" || text == "" {
			return errors.New("bopeep: usage: bopeep wait --on <who> <text>")
		}
		return report.Wait(env, *on, text)
	}
	text := strings.TrimSpace(strings.Join(args, " "))
	if text == "" {
		return fmt.Errorf("bopeep: usage: bopeep %s <text>", cmd)
	}
	if cmd == "title" {
		return report.Title(env, text)
	}
	return report.Ask(env, text)
}
