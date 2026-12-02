package closer

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/itochan/bopeep/internal/board"
	"github.com/itochan/bopeep/internal/closed"
	"github.com/itochan/bopeep/internal/execx"
	"github.com/itochan/bopeep/internal/gh"
	"github.com/itochan/bopeep/internal/mux"
)

var t0 = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

func TestHasUnsentInput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		want  bool
	}{
		{"empty prompt", []string{"❯ "}, false},
		{"typed text", []string{"❯ hello"}, true},
		{"boxed prompt", []string{"│ ❯ hello │"}, true},
		{"dim placeholder", []string{"\x1b[2m❯ Try \"fix lint\"\x1b[0m"}, false},
		{"text after dim", []string{"❯ \x1b[2mTry\x1b[0m x"}, true},
		{"no prompt line", []string{"some output", "more output"}, false},
		{"older prompt above", []string{"❯ old", "output", "❯ "}, false},
		{"empty boxed prompt", []string{"│ ❯          │"}, false},
		{"nbsp after prompt", []string{"❯ "}, false},
		{"dim then reset by 22", []string{"❯ \x1b[2mTry\x1b[22m x"}, true},
		{"dim with bold params", []string{"❯ \x1b[1;2mTry\x1b[m"}, false},
		{"colored text", []string{"\x1b[38;5;246m❯\x1b[39m hello"}, true},
		{"status line below", []string{"❯ hello", "  ? for shortcuts"}, true},
		{"empty SGR resets dim", []string{"❯ \x1b[2mTry\x1b[m x"}, true},
		{"truecolor text", []string{"❯ \x1b[38;2;215;119;87mhello\x1b[39m"}, true},
		{"256-colour index 2", []string{"❯ \x1b[38;5;2mhello\x1b[39m"}, true},
		{"truecolor background", []string{"❯ \x1b[48;2;2;2;2mhello\x1b[49m"}, true},
		{"underline colour", []string{"❯ \x1b[58;5;2mhello\x1b[59m"}, true},
		{"colon truecolor", []string{"❯ \x1b[38:2::215:2:87mhello"}, true},
		{"colon 256-colour", []string{"❯ \x1b[38:5:2mhello"}, true},
		{"zero in colour keeps dim", []string{"❯ \x1b[2m\x1b[38;2;0;0;0mTry\x1b[0m"}, false},
		{"22 as colour index keeps dim", []string{"❯ \x1b[2;38;5;22mTry\x1b[0m"}, false},
		{"colon zero keeps dim", []string{"❯ \x1b[2m\x1b[38:5:0mTry"}, false},
		{"dim after colour", []string{"❯ \x1b[38;5;246;2mTry\x1b[0m"}, false},
		{"truncated colour", []string{"❯ \x1b[38;2mhello"}, true},
		{"unknown colour space", []string{"❯ \x1b[38;9;2mhello"}, true},
		{"private marker", []string{"❯ \x1b[>4;2mhello"}, true},
		{"malformed clears dim", []string{"❯ \x1b[2mTry\x1b[1;!mhello"}, true},
		{"malformed never sets dim", []string{"❯ \x1b[2;!mhello"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasUnsentInput(tc.lines); got != tc.want {
				t.Errorf("HasUnsentInput(%q) = %v, want %v", tc.lines, got, tc.want)
			}
		})
	}
}

func pane(id, tab string, st mux.Status) mux.Pane {
	return mux.Pane{
		PaneID: id, TabID: tab, WorkspaceID: "w1", CWD: "/work/example/app",
		SessionID: "s-" + id, Status: st,
	}
}

func rowFor(p mux.Pane, detail string) board.Row {
	return board.Row{SessionID: p.SessionID, Pane: &p, Title: "title " + p.PaneID, Detail: detail, CWD: p.CWD}
}

func reasons(bs []Blocker) []string {
	out := make([]string, 0, len(bs))
	for _, b := range bs {
		out = append(out, b.Reason)
	}
	return out
}

func TestCheckBlockers(t *testing.T) {
	sel := pane("p1", "t1", mux.StatusIdle)
	other := pane("p2", "t1", mux.StatusWorking)
	elsewhere := pane("p3", "t2", mux.StatusWorking)
	fake := &mux.Fake{
		PanesVal: []mux.Pane{sel, other, elsewhere},
		Bottom: map[string][]string{
			"p1": {"❯ hello"},
			"p3": {"❯ typed in another tab"},
		},
	}
	rows := []board.Row{rowFor(sel, ""), rowFor(other, "working"), rowFor(elsewhere, "blocked")}

	got, err := Check(context.Background(), fake, rows[0], rows)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{ReasonUnsentInput, ReasonOtherWorking}
	if !slices.Equal(reasons(got), want) {
		t.Errorf("reasons = %q, want %q", reasons(got), want)
	}
}

func TestCheckBlockedAndAsk(t *testing.T) {
	sel := pane("p1", "t1", mux.StatusWorking) // the selected pane working is fine
	asked := pane("p2", "t1", mux.StatusIdle)
	blocked := pane("p3", "t1", mux.StatusBlocked)
	fake := &mux.Fake{PanesVal: []mux.Pane{sel, asked, blocked}}
	rows := []board.Row{rowFor(sel, "working"), rowFor(asked, "ask: which approach?"), rowFor(blocked, "blocked")}

	got, err := Check(context.Background(), fake, rows[0], rows)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{ReasonBlocked, ReasonUnansweredQuestion}
	if !slices.Equal(reasons(got), want) {
		t.Errorf("reasons = %q, want %q", reasons(got), want)
	}
}

func TestCheckDeduplicates(t *testing.T) {
	sel := pane("p1", "t1", mux.StatusIdle)
	a := pane("p2", "t1", mux.StatusWorking)
	b := pane("p3", "t1", mux.StatusWorking)
	fake := &mux.Fake{
		PanesVal: []mux.Pane{sel, a, b},
		Bottom:   map[string][]string{"p2": {"❯ x"}, "p3": {"❯ y"}},
	}
	rows := []board.Row{rowFor(sel, ""), rowFor(a, "working"), rowFor(b, "working")}

	got, err := Check(context.Background(), fake, rows[0], rows)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{ReasonUnsentInput, ReasonOtherWorking}
	if !slices.Equal(reasons(got), want) {
		t.Errorf("reasons = %q, want %q", reasons(got), want)
	}
}

func TestCheckClean(t *testing.T) {
	sel := pane("p1", "t1", mux.StatusIdle)
	fake := &mux.Fake{
		PanesVal: []mux.Pane{sel, pane("p2", "t2", mux.StatusWorking)},
		Bottom:   map[string][]string{"p1": {"done.", "❯ "}},
	}
	rows := []board.Row{rowFor(sel, "")}

	got, err := Check(context.Background(), fake, rows[0], rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("blockers = %q, want none", reasons(got))
	}
}

// failingMux wraps Fake with injectable errors.
type failingMux struct {
	*mux.Fake
	readErr  error
	closeErr error
}

func (f *failingMux) ReadBottom(ctx context.Context, p mux.Pane, n int) ([]string, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	return f.Fake.ReadBottom(ctx, p, n)
}

func (f *failingMux) CloseTab(ctx context.Context, p mux.Pane) error {
	_ = f.Fake.CloseTab(ctx, p)
	return f.closeErr
}

func TestCheckReadErrorIsUnsentInput(t *testing.T) {
	sel := pane("p1", "t1", mux.StatusIdle)
	m := &failingMux{Fake: &mux.Fake{PanesVal: []mux.Pane{sel}}, readErr: errors.New("pane gone")}
	rows := []board.Row{rowFor(sel, "")}

	got, err := Check(context.Background(), m, rows[0], rows)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{ReasonUnsentInput}; !slices.Equal(reasons(got), want) {
		t.Errorf("reasons = %q, want %q", reasons(got), want)
	}
}

func TestCheckRowWithoutPane(t *testing.T) {
	if _, err := Check(context.Background(), &mux.Fake{}, board.Row{SessionID: "s1"}, nil); err == nil {
		t.Error("Check on a row without a tab returned no error")
	}
}

func TestCloseRecordsThenCloses(t *testing.T) {
	p := pane("p1", "t1", mux.StatusIdle)
	row := rowFor(p, "")
	row.PR = &gh.PR{URL: "https://github.com/example/app/pull/42"}

	t.Run("ok", func(t *testing.T) {
		dir := t.TempDir()
		fake := &mux.Fake{}
		if err := Close(context.Background(), fake, dir, row, t0); err != nil {
			t.Fatal(err)
		}
		recs, err := closed.LoadAll(dir)
		if err != nil {
			t.Fatal(err)
		}
		want := closed.Record{TS: t0, SessionID: "s-p1", CWD: "/work/example/app", Title: "title p1", PRURL: "https://github.com/example/app/pull/42"}
		if len(recs) != 1 || recs[0] != want {
			t.Errorf("records = %+v, want [%+v]", recs, want)
		}
		if !slices.Equal(fake.Calls, []string{"close t1"}) {
			t.Errorf("Calls = %v, want [close t1]", fake.Calls)
		}
	})

	t.Run("close fails", func(t *testing.T) {
		dir := t.TempDir()
		m := &failingMux{Fake: &mux.Fake{}, closeErr: errors.New("herdr down")}
		err := Close(context.Background(), m, dir, row, t0)
		if err == nil || !strings.Contains(err.Error(), "herdr down") {
			t.Errorf("err = %v, want the CloseTab error", err)
		}
		recs, lerr := closed.LoadAll(dir)
		if lerr != nil {
			t.Fatal(lerr)
		}
		if len(recs) != 1 {
			t.Errorf("records = %+v, want the record kept", recs)
		}
	})

	t.Run("append fails", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		fake := &mux.Fake{}
		if err := Close(context.Background(), fake, file, row, t0); err == nil {
			t.Error("Close succeeded although the record could not be written")
		}
		if len(fake.Calls) != 0 {
			t.Errorf("Calls = %v, want the tab left open", fake.Calls)
		}
	})
}

// git runs git in dir with a throwaway identity and no signing.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{
		"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
		"-C", dir,
	}, args...)
	out, err := exec.Command("git", full...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// newWorktree makes a repository with one commit and a linked worktree, and
// returns both paths.
func newWorktree(t *testing.T) (repo, wt string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	root := t.TempDir()
	repo = filepath.Join(root, "app")
	wt = filepath.Join(root, "app-feature")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "README")
	git(t, repo, "commit", "-q", "-m", "init")
	git(t, repo, "worktree", "add", "-q", "-b", "feature", wt)
	return repo, wt
}

func TestWorktreeRemovable(t *testing.T) {
	repo, wt := newWorktree(t)
	merged := &gh.PR{State: "MERGED"}
	ctx := context.Background()

	if ok, reason := WorktreeRemovable(ctx, execx.OS, wt, merged); !ok {
		t.Errorf("linked, merged, clean: got false (%q), want true", reason)
	}
	if ok, reason := WorktreeRemovable(ctx, execx.OS, repo, merged); ok || reason != ReasonNotLinked {
		t.Errorf("main worktree: got %v %q, want false %q", ok, reason, ReasonNotLinked)
	}
	if ok, reason := WorktreeRemovable(ctx, execx.OS, wt, &gh.PR{State: "OPEN"}); ok || reason != ReasonNotMerged {
		t.Errorf("open PR: got %v %q, want false %q", ok, reason, ReasonNotMerged)
	}
	if ok, reason := WorktreeRemovable(ctx, execx.OS, wt, nil); ok || reason != ReasonNoPR {
		t.Errorf("no PR: got %v %q, want false %q", ok, reason, ReasonNoPR)
	}
	if ok, reason := WorktreeRemovable(ctx, execx.OS, t.TempDir(), merged); ok || reason != ReasonNotGit {
		t.Errorf("not a repository: got %v %q, want false %q", ok, reason, ReasonNotGit)
	}

	if err := os.WriteFile(filepath.Join(wt, "scratch.txt"), []byte("wip\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, reason := WorktreeRemovable(ctx, execx.OS, wt, merged); ok || reason != "uncommitted changes" {
		t.Errorf("dirty: got %v %q, want false %q", ok, reason, "uncommitted changes")
	}
}

func TestRemoveWorktree(t *testing.T) {
	repo, wt := newWorktree(t)
	if err := RemoveWorktree(context.Background(), execx.OS, wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("worktree still exists (stat err = %v)", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "README")); err != nil {
		t.Errorf("main worktree damaged: %v", err)
	}
}

func TestRemoveWorktreeNoForce(t *testing.T) {
	var calls [][]string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		if slices.Contains(args, "--git-common-dir") {
			return []byte("/work/example/app/.git\n"), nil
		}
		return nil, nil
	}
	if err := RemoveWorktree(context.Background(), run, "/work/example/app-feature"); err != nil {
		t.Fatal(err)
	}
	want := []string{"git", "-C", "/work/example/app/.git", "worktree", "remove", "/work/example/app-feature"}
	if len(calls) == 0 || !slices.Equal(calls[len(calls)-1], want) {
		t.Errorf("calls = %q, want last %q", calls, want)
	}
	for _, c := range calls {
		if slices.Contains(c, "--force") || slices.Contains(c, "-f") {
			t.Errorf("call %q forces the removal", c)
		}
	}
}

func TestIgnoredFiles(t *testing.T) {
	repo, wt := newWorktree(t)
	ctx := context.Background()

	got, err := IgnoredFiles(ctx, execx.OS, wt)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("ignored = %q, want none", got)
	}

	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".env\n*.log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".gitignore")
	git(t, repo, "commit", "-q", "-m", "ignore")
	git(t, wt, "merge", "-q", "--ff-only", "main")
	for _, f := range []string{".env", "debug.log"} {
		if err := os.WriteFile(filepath.Join(wt, f), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if ok, reason := WorktreeRemovable(ctx, execx.OS, wt, &gh.PR{State: "MERGED"}); !ok {
		t.Errorf("ignored files made the worktree unremovable: %q", reason)
	}
	got, err = IgnoredFiles(ctx, execx.OS, wt)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".env", "debug.log"}; !slices.Equal(got, want) {
		t.Errorf("ignored = %q, want %q", got, want)
	}

	if _, err := IgnoredFiles(ctx, execx.OS, t.TempDir()); err == nil {
		t.Error("IgnoredFiles outside a repository returned no error")
	}
}

func TestCheckAbortsWhenPaneChanged(t *testing.T) {
	sel := pane("p1", "t1", mux.StatusIdle)
	cleared := sel
	cleared.SessionID = "s-after-clear"
	moved := sel
	moved.TabID = "t9"
	for _, tc := range []struct {
		name  string
		fresh []mux.Pane
	}{
		{"pane gone", []mux.Pane{pane("p2", "t1", mux.StatusIdle)}},
		{"session changed", []mux.Pane{cleared}},
		{"pane moved to another tab", []mux.Pane{moved}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &mux.Fake{PanesVal: tc.fresh}
			row := rowFor(sel, "")
			bs, err := Check(context.Background(), fake, row, []board.Row{row})
			if err == nil {
				t.Fatalf("Check = %v, nil; want an error", bs)
			}
			if len(fake.Calls) != 0 {
				t.Errorf("Calls = %v, want none", fake.Calls)
			}
		})
	}
}
