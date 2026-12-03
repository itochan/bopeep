// Command bopeep tracks Claude Code sessions in Herdr tabs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/itochan/bopeep/internal/execx"
	"github.com/itochan/bopeep/internal/gh"
	"github.com/itochan/bopeep/internal/hook"
	"github.com/itochan/bopeep/internal/mux/detect"
	"github.com/itochan/bopeep/internal/paths"
	"github.com/itochan/bopeep/internal/report"
	"github.com/itochan/bopeep/internal/tui"
)

const openURLTimeout = 20 * time.Second

const usage = `usage: bopeep <command>

commands:
` + "\ttui\t\tshow the board of sessions and reviews\n" +
	"\thook <Event>\trecord a Claude Code hook event (reads JSON on stdin)\n" +
	"\thooks\t\tprint the settings.json snippet that installs the hooks\n" +
	"\ttitle <text>\treport what this session is doing\n" +
	"\task <text>\treport a question for the human\n" +
	"\twait --on <who> <text>\treport that the next move is someone else's\n" +
	"\tlink <ref>\treport the PR or issue this session is tied to (URL, or owner/repo#N for a PR)\n"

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
		// A hook must never fail or disturb Claude Code, so a missing event
		// name or state directory is ignored silently.
		if len(args) < 3 {
			return 0
		}
		dir, err := paths.StateDir(os.Getenv)
		if err != nil {
			return 0
		}
		env := hook.Env{Getenv: os.Getenv, Now: time.Now, StateDir: dir}
		return hook.Run(args[2], stdin, stdout, env)
	case "hooks":
		return runHooks(stdout, stderr)
	case "title", "ask", "wait", "link":
		return runReport(args[1], args[2:], stderr)
	case "tui":
		return runTUI(stderr)
	}
	_, _ = fmt.Fprintf(stderr, "bopeep: unknown command %q\n\n%s", args[1], usage)
	return 2
}

func runTUI(stderr io.Writer) int {
	dir, err := paths.StateDir(os.Getenv)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	d := tui.Deps{
		StateDir: dir,
		Mux:      detect.Detect(context.Background(), os.Getenv, execx.OS),
		GH:       gh.Client{Run: execx.OS},
		Now:      time.Now,
		OpenURL:  openPR,
		Git:      execx.OS,
		LookPath: exec.LookPath,
	}
	if home, err := os.UserHomeDir(); err == nil {
		d.ProjectsDir = filepath.Join(home, ".claude", "projects")
	}
	if err := tui.Run(d); err != nil {
		_, _ = fmt.Fprintf(stderr, "bopeep: tui: %v\n", err)
		return 1
	}
	return 0
}

// openPR opens a pull request in the browser through gh.
func openPR(url string) error {
	ctx, cancel := context.WithTimeout(context.Background(), openURLTimeout)
	defer cancel()
	_, err := execx.OS(ctx, "gh", "pr", "view", "--web", url)
	return err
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
	dir, err := paths.StateDir(os.Getenv)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	env := hook.Env{Getenv: os.Getenv, Now: time.Now, StateDir: dir}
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
