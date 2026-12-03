package start

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/itochan/bopeep/internal/mux"
)

// fakeGit answers `git -C <dir> rev-parse ...` from commonDir and
// `git -C <dir> remote get-url origin` from origin, and `ghq list ...` with
// ghq. Unknown dirs fail like a non-repository. It records every command.
type fakeGit struct {
	commonDir map[string]string // dir → git common dir
	origin    map[string]string // dir → origin URL
	ghq       string
	calls     []string
}

func (f *fakeGit) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch {
	case name == "ghq":
		return []byte(f.ghq), nil
	case name == "git" && len(args) > 2 && args[2] == "rev-parse":
		if d, ok := f.commonDir[args[1]]; ok {
			return []byte(d + "\n"), nil
		}
	case name == "git" && len(args) > 2 && args[2] == "remote":
		if u, ok := f.origin[args[1]]; ok {
			return []byte(u + "\n"), nil
		}
	}
	return nil, errors.New("fatal: not a git repository")
}

func (f *fakeGit) ran(prefix string) bool {
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func withGhq(string) (string, error)    { return "/usr/local/bin/ghq", nil }
func withoutGhq(string) (string, error) { return "", errors.New("not found") }

func p(ws, cwd string) mux.Pane { return mux.Pane{PaneID: ws + cwd, WorkspaceID: ws, CWD: cwd} }

func TestLocateFromPane(t *testing.T) {
	g := &fakeGit{
		commonDir: map[string]string{"/src/app/.claude/worktrees/pr-1": "/src/app/.git", "/src/other": "/src/other/.git"},
		origin:    map[string]string{"/src/app": "git@github.com:example/app.git", "/src/other": "https://github.com/example/other"},
	}
	panes := []mux.Pane{p("w1", "/src/app/.claude/worktrees/pr-1"), p("w2", "/src/other")}
	got, err := Locate(context.Background(), g.run, withGhq, panes, "example/app")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Target{WorkspaceID: "w1", CWD: "/src/app"}); got != want {
		t.Errorf("Locate = %+v, want %+v", got, want)
	}
	if g.ran("ghq") {
		t.Error("ran ghq although a pane matched")
	}
}

func appRepo() *fakeGit {
	return &fakeGit{
		commonDir: map[string]string{"/src/app": "/src/app/.git", "/src/app/sub": "/src/app/.git", "/src/app/x": "/src/app/.git"},
		origin:    map[string]string{"/src/app": "https://github.com/example/app.git"},
	}
}

func TestLocatePrefersMostPanes(t *testing.T) {
	panes := []mux.Pane{p("w1", "/src/app"), p("w2", "/src/app/sub"), p("w2", "/src/app/x")}
	got, err := Locate(context.Background(), appRepo().run, withGhq, panes, "example/app")
	if err != nil || got.WorkspaceID != "w2" {
		t.Errorf("Locate = %+v, %v; want workspace w2", got, err)
	}
}

func TestLocateTieByWorkspaceID(t *testing.T) {
	panes := []mux.Pane{p("w2", "/src/app/sub"), p("w1", "/src/app")}
	got, err := Locate(context.Background(), appRepo().run, withGhq, panes, "example/app")
	if err != nil || got.WorkspaceID != "w1" {
		t.Errorf("Locate = %+v, %v; want workspace w1", got, err)
	}
}

func TestLocateCaseInsensitive(t *testing.T) {
	g := appRepo()
	g.origin["/src/app"] = "https://github.com/Example/App.git"
	got, err := Locate(context.Background(), g.run, withGhq, []mux.Pane{p("w1", "/src/app")}, "example/app")
	if err != nil || got.WorkspaceID != "w1" {
		t.Errorf("Locate = %+v, %v; want workspace w1", got, err)
	}
}

func TestLocateGhq(t *testing.T) {
	g := appRepo()
	g.ghq = "/home/u/src/github.com/example/app\n"
	got, err := Locate(context.Background(), g.run, withGhq, []mux.Pane{p("w1", "/elsewhere")}, "example/app")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Target{CWD: "/home/u/src/github.com/example/app"}); got != want {
		t.Errorf("Locate = %+v, want %+v", got, want)
	}
	if !g.ran("ghq list -p -e github.com/example/app") {
		t.Errorf("calls = %q, want ghq list -p -e github.com/example/app", g.calls)
	}
}

func TestLocateNoGhq(t *testing.T) {
	g := appRepo()
	_, err := Locate(context.Background(), g.run, withoutGhq, nil, "example/app")
	if !errors.Is(err, ErrNoClone) {
		t.Errorf("err = %v, want ErrNoClone", err)
	}
	if g.ran("ghq") {
		t.Error("ran ghq although it is not installed")
	}
}

func TestLocateGhqEmpty(t *testing.T) {
	_, err := Locate(context.Background(), appRepo().run, withGhq, nil, "example/app")
	if !errors.Is(err, ErrNoClone) {
		t.Errorf("err = %v, want ErrNoClone", err)
	}
}

func TestSpec(t *testing.T) {
	got := Spec(Target{WorkspaceID: "w1", CWD: "/src/app"}, "example/app", 42)
	want := mux.OpenSpec{WorkspaceID: "w1", CWD: "/src/app", Label: "#42", Command: "claude -w '#42'"}
	if got != want {
		t.Errorf("Spec = %+v, want %+v", got, want)
	}
	got = Spec(Target{CWD: "/src/app"}, "example/app", 42)
	want = mux.OpenSpec{CWD: "/src/app", Label: "app", Command: "claude -w '#42'"}
	if got != want {
		t.Errorf("Spec (new workspace) = %+v, want %+v", got, want)
	}
}
