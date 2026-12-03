package tui

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/itochan/bopeep/internal/board"
	"github.com/itochan/bopeep/internal/closed"
	"github.com/itochan/bopeep/internal/closer"
	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/gh"
	"github.com/itochan/bopeep/internal/mux"
	"github.com/itochan/bopeep/internal/repo"
	"github.com/itochan/bopeep/internal/transcript"
)

var t0 = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

const (
	pr42URL = "https://github.com/example/app/pull/42"
	pr43URL = "https://github.com/example/app/pull/43"
)

func fixedNow(t time.Time) func() time.Time { return func() time.Time { return t } }

func testDeps(t *testing.T, m mux.Mux) Deps {
	t.Helper()
	d := Deps{
		StateDir: t.TempDir(),
		GH: gh.Client{Run: func(context.Context, string, ...string) ([]byte, error) {
			return nil, errors.New("gh must not run in this test")
		}},
		Now:     fixedNow(t0),
		OpenURL: func(string) error { return errors.New("OpenURL must not run in this test") },
		Git: func(context.Context, string, ...string) ([]byte, error) {
			return nil, errors.New("not a git repository")
		},
	}
	if m != nil {
		d.Mux = m
	}
	return d
}

func testPane(sid string, st mux.Status, label string) mux.Pane {
	return mux.Pane{
		PaneID: "p-" + sid, TabID: "t-" + sid, WorkspaceID: "w1",
		CWD: "/work/example/app", TabLabel: label, SessionID: sid, Status: st,
	}
}

func keyPress(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	r := []rune(k)[0]
	return tea.KeyPressMsg{Code: r, Text: k}
}

// send feeds msgs to the model in order, dropping the returned commands.
func send(t *testing.T, m tea.Model, msgs ...tea.Msg) tea.Model {
	t.Helper()
	for _, msg := range msgs {
		m, _ = m.Update(msg)
	}
	return m
}

func render(m tea.Model) string { return m.View().Content }

func lineWith(t *testing.T, out, sub string) string {
	t.Helper()
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, sub) {
			return line
		}
	}
	t.Fatalf("no line contains %q:\n%s", sub, out)
	return ""
}

func snapshot(at time.Time, queue []string, prs ...gh.PR) gh.Snapshot {
	s := gh.Snapshot{FetchedAt: at, Queue: queue, PRs: map[string]gh.PR{}}
	for _, pr := range prs {
		s.PRs[pr.URL] = pr
	}
	return s
}

func queuedPR(n int) gh.PR {
	return gh.PR{
		URL: prURL(n), Repo: "example/app", Number: n, Author: "bob",
		State: "OPEN", HeadOID: "h1", RequestedMe: true,
	}
}

func newCommitsPR(n int) gh.PR {
	return gh.PR{
		URL: prURL(n), Repo: "example/app", Number: n, Author: "bob",
		State: "OPEN", HeadOID: "h2", MyReview: &gh.Review{State: "COMMENTED", CommitOID: "h1"},
	}
}

func prURL(n int) string {
	switch n {
	case 42:
		return pr42URL
	case 43:
		return pr43URL
	}
	panic("unknown PR")
}

func closedRecords(sid, url string) []closed.Record {
	return []closed.Record{{TS: t0, SessionID: sid, CWD: "/work/example/app", Title: "closed work", PRURL: url}}
}

// rowPRs lists the PR URLs on the model's rows, sorted.
func rowPRs(m tea.Model) []string {
	var out []string
	for _, r := range m.(model).rows {
		if r.PR != nil {
			out = append(out, r.PR.URL)
		}
	}
	slices.Sort(out)
	return out
}

// runCmd runs cmd and returns its message, or nil for a nil cmd.
func runCmd(cmd tea.Cmd) tea.Msg {
	if cmd == nil {
		return nil
	}
	return cmd()
}

// runAll runs cmd, expanding batches, and returns every message produced.
func runAll(cmd tea.Cmd) []tea.Msg {
	msg := runCmd(cmd)
	if b, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			out = append(out, runAll(c)...)
		}
		return out
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

func TestEnterFocusesPane(t *testing.T) {
	fake := &mux.Fake{PanesVal: []mux.Pane{testPane("s1", mux.StatusIdle, "work")}}
	m := send(t, New(testDeps(t, fake)), panesMsg{panes: fake.PanesVal})

	_, cmd := m.Update(keyPress("enter"))
	runCmd(cmd)
	if !slices.Contains(fake.Calls, "focus t-s1") {
		t.Errorf("Calls = %v, want focus t-s1", fake.Calls)
	}
}

func TestEnterOpensURLWithoutPane(t *testing.T) {
	var opened []string
	d := testDeps(t, nil)
	d.OpenURL = func(u string) error { opened = append(opened, u); return nil }
	m := send(t, New(d), cacheMsg{snap: snapshot(t0, []string{pr42URL}, queuedPR(42))}, keyPress("j"))

	_, cmd := m.Update(keyPress("enter"))
	runCmd(cmd)
	if !slices.Equal(opened, []string{pr42URL}) {
		t.Errorf("opened = %v, want [%s]", opened, pr42URL)
	}
}

func TestEnterErrorShownInFooter(t *testing.T) {
	d := testDeps(t, nil)
	d.OpenURL = func(string) error { return errors.New("no browser") }
	m := send(t, New(d), cacheMsg{snap: snapshot(t0, []string{pr42URL}, queuedPR(42))}, keyPress("j"))

	m, cmd := m.Update(keyPress("enter"))
	m = send(t, m, runCmd(cmd))
	if out := render(m); !strings.Contains(out, "no browser") {
		t.Errorf("footer lacks the OpenURL error:\n%s", out)
	}
}

func TestGHErrorKeepsCache(t *testing.T) {
	d := testDeps(t, nil)
	d.Now = fixedNow(t0.Add(12 * time.Minute))
	m := send(t, New(d), cacheMsg{snap: snapshot(t0, []string{pr42URL}, queuedPR(42))})

	failed := snapshot(t0.Add(12*time.Minute), nil, newCommitsPR(43))
	failed.Err = "gh search prs: exit status 1: HTTP 502"
	m, cmd := m.Update(fetchMsg{snap: failed})
	runCmd(cmd)

	// The cached row stays and the newly fetched PR is overlaid.
	if got := rowPRs(m); !slices.Equal(got, []string{pr42URL, pr43URL}) {
		t.Errorf("row PRs = %v, want [%s %s]", got, pr42URL, pr43URL)
	}
	want := "gh: error: gh search prs: exit status 1: HTTP 502 (cache 12m ago)"
	if out := render(m); !strings.Contains(out, want) {
		t.Errorf("footer lacks %q:\n%s", want, out)
	}
	if _, err := os.Stat(filepath.Join(d.StateDir, "cache", "github.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("failed fetch was saved to the cache (stat err = %v)", err)
	}
}

func TestGHErrorTruncatedTo60(t *testing.T) {
	m := send(t, New(testDeps(t, nil)), fetchMsg{snap: gh.Snapshot{Err: strings.Repeat("x", 80)}})
	out := render(m)
	if !strings.Contains(out, "gh: error: "+strings.Repeat("x", 60)) || strings.Contains(out, strings.Repeat("x", 61)) {
		t.Errorf("error not cut to 60 chars:\n%s", out)
	}
}

func TestFetchOKSavesCache(t *testing.T) {
	d := testDeps(t, nil)
	m := New(d)
	ok := snapshot(t0, []string{pr42URL}, queuedPR(42))
	m, cmd := m.Update(fetchMsg{snap: ok})
	m = send(t, m, runCmd(cmd))

	got, err := gh.LoadCache(d.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Queue, ok.Queue) {
		t.Errorf("saved Queue = %v, want %v", got.Queue, ok.Queue)
	}
	if got := rowPRs(m); !slices.Equal(got, []string{pr42URL}) {
		t.Errorf("row PRs after a good fetch = %v", got)
	}
	if out := render(m); !strings.Contains(out, "gh: ok") {
		t.Errorf("footer after a good fetch:\n%s", out)
	}
}

func TestViewerFailureStopsGitHub(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  viewerMsg
		want string
	}{
		{"error", viewerMsg{err: errors.New("gh: not logged in")}, "gh: error: gh: not logged in"},
		{"empty login", viewerMsg{}, "gh: error: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &mux.Fake{PanesVal: []mux.Pane{testPane("s1", mux.StatusIdle, "still-shown")}}
			m := send(t, New(testDeps(t, fake)), localMsg{}, panesMsg{panes: fake.PanesVal}, tc.msg)
			m, cmd := m.Update(ghTickMsg{})
			if mm := m.(model); mm.fetching {
				t.Error("GitHub fetch started after the viewer failed")
			}
			_ = cmd // only the next tick; running it would sleep 5 minutes
			out := render(m)
			if !strings.Contains(out, tc.want) {
				t.Errorf("footer lacks %q:\n%s", tc.want, out)
			}
			if !strings.Contains(out, "still-shown") {
				t.Errorf("sessions disappeared after the viewer failed:\n%s", out)
			}
		})
	}
}

func TestFetchWaitsForViewerAndLoads(t *testing.T) {
	fake := &mux.Fake{}
	m := New(testDeps(t, fake))
	m = send(t, m, viewerMsg{login: "alice"})
	if m.(model).fetching {
		t.Fatal("fetch started before sessions were loaded")
	}
	m = send(t, m, localMsg{}, panesMsg{})
	if !m.(model).fetching {
		t.Fatal("fetch did not start once viewer and loads were ready")
	}
}

func TestKeysMoveSelection(t *testing.T) {
	fake := &mux.Fake{PanesVal: []mux.Pane{
		testPane("s1", mux.StatusIdle, "first"),
		testPane("s2", mux.StatusIdle, "second"),
	}}
	m := send(t, New(testDeps(t, fake)), panesMsg{panes: fake.PanesVal})
	sel := func() string { return m.(model).selected().SessionID }

	first := sel()
	for _, k := range []string{"j", "down"} {
		m = send(t, m, keyPress(k))
		if sel() == first {
			t.Errorf("%s did not move the selection", k)
		}
		m = send(t, m, keyPress("k"))
		if sel() != first {
			t.Errorf("k did not move back after %s", k)
		}
	}
	m = send(t, m, keyPress("up"))
	if sel() != first {
		t.Error("up past the top moved the selection")
	}
	if out := render(m); !strings.Contains(out, first) {
		t.Errorf("detail lacks the selected session id %q:\n%s", first, out)
	}
}

func TestQuitKeys(t *testing.T) {
	for _, k := range []string{"q", "ctrl+c"} {
		_, cmd := New(testDeps(t, nil)).Update(keyPress(k))
		if _, ok := runCmd(cmd).(tea.QuitMsg); !ok {
			t.Errorf("%s did not quit", k)
		}
	}
}

func TestLoadLocal(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "s1.jsonl")
	if err := os.WriteFile(tr, []byte(`{"type":"custom-title","customTitle":"from transcript"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := events.Append(dir, events.Event{TS: t0, Event: "SessionStart", SessionID: "s1", TranscriptPath: tr}); err != nil {
		t.Fatal(err)
	}
	if err := closed.Append(dir, closed.Record{TS: t0, SessionID: "s0"}); err != nil {
		t.Fatal(err)
	}

	msg, ok := loadLocal(dir, "", nil, nil, transcript.NewReader(), nil, 3)().(localMsg)
	if !ok {
		t.Fatal("loadLocal did not return a localMsg")
	}
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	if msg.seq != 3 || len(msg.events["s1"]) != 1 || len(msg.closed) != 1 {
		t.Errorf("localMsg = %+v", msg)
	}
	if got := msg.transcripts["s1"].CustomTitle; got != "from transcript" {
		t.Errorf("transcript title = %q", got)
	}
}

func TestEventsSignatureChangesOnAppend(t *testing.T) {
	dir := t.TempDir()
	before := eventsSignature(dir)
	if err := events.Append(dir, events.Event{TS: t0, Event: "SessionStart", SessionID: "s1"}); err != nil {
		t.Fatal(err)
	}
	mid := eventsSignature(dir)
	if mid.Equal(before) {
		t.Error("signature unchanged after creating an events file")
	}
	// Appending to an existing file leaves the directory mtime alone; the
	// signature must still change.
	f := filepath.Join(dir, "events", "s1.jsonl")
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(f, later, later); err != nil {
		t.Fatal(err)
	}
	if eventsSignature(dir).Equal(mid) {
		t.Error("signature unchanged after an events file changed")
	}
}

func TestStaleLoadIgnored(t *testing.T) {
	fake := &mux.Fake{}
	m := send(t, New(testDeps(t, fake)),
		panesMsg{seq: 2, panes: []mux.Pane{testPane("s2", mux.StatusIdle, "newer")}},
		panesMsg{seq: 1, panes: []mux.Pane{testPane("s1", mux.StatusIdle, "older")}},
	)
	if out := render(m); strings.Contains(out, "older") || !strings.Contains(out, "newer") {
		t.Errorf("a stale pane load replaced a newer one:\n%s", out)
	}
}

func TestTUIConfirmFlow(t *testing.T) {
	p := testPane("s1", mux.StatusIdle, "work")
	fake := &mux.Fake{PanesVal: []mux.Pane{p}, Bottom: map[string][]string{p.PaneID: {"❯ hello"}}}
	d := testDeps(t, fake)
	m := send(t, New(d), panesMsg{panes: fake.PanesVal})

	m, cmd := m.Update(keyPress("x"))
	m = send(t, m, runCmd(cmd))
	out := render(m)
	for _, want := range []string{`Close tab "work"?`, "- unsent input", "y close  any other key cancel"} {
		if !strings.Contains(out, want) {
			t.Errorf("confirm screen lacks %q:\n%s", want, out)
		}
	}

	m, cmd = m.Update(keyPress("n"))
	m = send(t, m, runAll(cmd)...)
	if slices.Contains(fake.Calls, "close t-s1") {
		t.Fatalf("n closed the tab: Calls = %v", fake.Calls)
	}
	if out := render(m); strings.Contains(out, "Close tab") || !strings.Contains(out, "work") {
		t.Errorf("n did not return to the board:\n%s", out)
	}

	m, cmd = m.Update(keyPress("x"))
	m = send(t, m, runCmd(cmd))
	m, cmd = m.Update(keyPress("y"))
	m = send(t, m, runAll(cmd)...)
	if !slices.Contains(fake.Calls, "close t-s1") {
		t.Fatalf("y did not close the tab: Calls = %v", fake.Calls)
	}
	recs, err := closed.LoadAll(d.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].SessionID != "s1" {
		t.Errorf("closed records = %+v, want one for s1", recs)
	}
	if out := render(m); !strings.Contains(out, `closed "work"`) {
		t.Errorf("footer lacks the close notice:\n%s", out)
	}
}

func TestTUICloseWithoutBlockers(t *testing.T) {
	p := testPane("s1", mux.StatusIdle, "work")
	fake := &mux.Fake{PanesVal: []mux.Pane{p}, Bottom: map[string][]string{p.PaneID: {"❯ "}}}
	m := send(t, New(testDeps(t, fake)), panesMsg{panes: fake.PanesVal})

	m, cmd := m.Update(keyPress("x"))
	m, cmd = m.Update(runCmd(cmd))
	if out := render(m); strings.Contains(out, "Close tab") {
		t.Errorf("confirm shown for a clean tab:\n%s", out)
	}
	runCmd(cmd)
	if !slices.Contains(fake.Calls, "close t-s1") {
		t.Errorf("clean tab not closed: Calls = %v", fake.Calls)
	}
}

func TestTUICloseErrorShown(t *testing.T) {
	m := send(t, New(testDeps(t, &mux.Fake{})), closeMsg{
		row: board.Row{Title: "work"}, err: errors.New("close tab: herdr down"),
	})
	if out := render(m); !strings.Contains(out, "herdr down") {
		t.Errorf("footer lacks the close error:\n%s", out)
	}
}

func TestXWithoutTabDoesNothing(t *testing.T) {
	fake := &mux.Fake{}
	m := send(t, New(testDeps(t, fake)),
		panesMsg{},
		localMsg{closed: closedRecords("s9", pr42URL)},
		cacheMsg{snap: snapshot(t0, nil, newCommitsPR(42))},
	)
	if r := m.(model).selected(); r.Closed == nil {
		t.Fatalf("selected row is not the closed session: %+v", r)
	}
	m, cmd := m.Update(keyPress("x"))
	if cmd != nil {
		t.Errorf("x on a row without a tab returned a command")
	}
	if out := render(m); strings.Contains(out, "Close tab") {
		t.Errorf("x on a row without a tab asked to close:\n%s", out)
	}
}

func TestTUIWorktreePrompt(t *testing.T) {
	const wt = "/work/example/app-feature"
	var calls [][]string
	d := testDeps(t, &mux.Fake{})
	d.Git = func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		switch {
		case slices.Contains(args, "--git-dir"):
			return []byte("/work/example/app/.git/worktrees/app-feature\n"), nil
		case slices.Contains(args, "--git-common-dir"):
			return []byte("/work/example/app/.git\n"), nil
		}
		return nil, nil
	}
	row := board.Row{SessionID: "s1", Title: "work", CWD: wt, PR: &gh.PR{URL: pr42URL, State: "MERGED"}}

	for _, tc := range []struct {
		key        string
		wantRemove bool
	}{{"n", false}, {"y", true}} {
		t.Run(tc.key, func(t *testing.T) {
			calls = nil
			m, cmd := send(t, New(d), tea.WindowSizeMsg{Width: 120, Height: 20}).Update(closeMsg{row: row})
			m = send(t, m, runAll(cmd)...)
			want := "Remove worktree?\n" + wt + "\n"
			if out := render(m); !strings.Contains(out, want) {
				t.Fatalf("view lacks %q:\n%s", want, out)
			}

			m, cmd = m.Update(keyPress(tc.key))
			m = send(t, m, runAll(cmd)...)
			removed := slices.ContainsFunc(calls, func(c []string) bool { return slices.Contains(c, "remove") })
			if removed != tc.wantRemove {
				t.Errorf("worktree remove ran = %v, want %v (calls %q)", removed, tc.wantRemove, calls)
			}
			out := render(m)
			if strings.Contains(out, want) {
				t.Errorf("prompt still shown after %s:\n%s", tc.key, out)
			}
			if tc.wantRemove && !strings.Contains(out, "removed worktree "+wt) {
				t.Errorf("footer lacks the removal notice:\n%s", out)
			}
		})
	}
}

func TestTUIWorktreeKeptNotice(t *testing.T) {
	for _, tc := range []struct {
		reason string
		want   string // empty: no worktree word at all
	}{
		{closer.ReasonNotMerged, `closed "work"; worktree kept: PR not merged`},
		{closer.ReasonUncommitted, `closed "work"; worktree kept: uncommitted changes`},
		{closer.ReasonNotLinked, ""},
		{closer.ReasonNotGit, ""},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			m := send(t, New(testDeps(t, &mux.Fake{})),
				tea.WindowSizeMsg{Width: 120, Height: 20},
				worktreeMsg{title: "work", path: "/work/example/app-feature", reason: tc.reason},
			)
			out := render(m)
			if tc.want == "" {
				if strings.Contains(out, "worktree") {
					t.Errorf("notice about a non-linked worktree:\n%s", out)
				}
				return
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("view lacks %q:\n%s", tc.want, out)
			}
		})
	}
}

func TestTUIWorktreePromptWarnsIgnored(t *testing.T) {
	const wt = "/work/example/app-feature"
	for _, tc := range []struct {
		name    string
		ignored string
		want    string
	}{
		{"none", "", "Remove worktree?\n" + wt + "\n\ny remove  any other key keep"},
		{"one", "!! .env\n", "Remove worktree?\n" + wt + "\n1 ignored entry (e.g. .env) will be deleted.\n\ny remove  any other key keep"},
		{"several", "!! .env\n!! node_modules/\n!! debug.log\n", "Remove worktree?\n" + wt + "\n3 ignored entries (e.g. .env) will be deleted.\n\ny remove  any other key keep"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := testDeps(t, &mux.Fake{})
			d.Git = func(_ context.Context, _ string, args ...string) ([]byte, error) {
				switch {
				case slices.Contains(args, "--git-dir"):
					return []byte("/work/example/app/.git/worktrees/app-feature\n"), nil
				case slices.Contains(args, "--git-common-dir"):
					return []byte("/work/example/app/.git\n"), nil
				case slices.Contains(args, "--ignored"):
					return []byte(tc.ignored), nil
				}
				return nil, nil
			}
			row := board.Row{SessionID: "s1", Title: "work", CWD: wt, PR: &gh.PR{URL: pr42URL, State: "MERGED"}}
			m, cmd := send(t, New(d), tea.WindowSizeMsg{Width: 120, Height: 20}).Update(closeMsg{row: row})
			m = send(t, m, runAll(cmd)...)
			if out := render(m); !strings.Contains(out, tc.want) {
				t.Errorf("view lacks %q:\n%s", tc.want, out)
			}
		})
	}
}

func TestTUIWorktreeIgnoredListFails(t *testing.T) {
	d := testDeps(t, &mux.Fake{})
	d.Git = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch {
		case slices.Contains(args, "--git-dir"):
			return []byte("/work/example/app/.git/worktrees/app-feature\n"), nil
		case slices.Contains(args, "--git-common-dir"):
			return []byte("/work/example/app/.git\n"), nil
		case slices.Contains(args, "--ignored"):
			return nil, errors.New("git status failed")
		}
		return nil, nil
	}
	row := board.Row{SessionID: "s1", Title: "work", CWD: "/work/example/app-feature", PR: &gh.PR{URL: pr42URL, State: "MERGED"}}
	m, cmd := send(t, New(d), tea.WindowSizeMsg{Width: 120, Height: 20}).Update(closeMsg{row: row})
	m = send(t, m, runAll(cmd)...)
	out := render(m)
	if strings.Contains(out, "Remove worktree") {
		t.Errorf("asked to remove although ignored files could not be listed:\n%s", out)
	}
	if !strings.Contains(out, "worktree kept: git status failed") {
		t.Errorf("view lacks the kept notice:\n%s", out)
	}
}

func TestFetchWithPRErrorSavesCacheAndShowsIt(t *testing.T) {
	d := testDeps(t, nil)
	m := New(d)
	snap := snapshot(t0, []string{pr42URL})
	snap.PRErrs = map[string]string{pr42URL: "Could not resolve to a PullRequest"}
	m, cmd := m.Update(fetchMsg{snap: snap})
	m = send(t, m, runCmd(cmd))

	got, err := gh.LoadCache(d.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if !got.FetchedAt.Equal(t0) || got.PRErrs[pr42URL] == "" {
		t.Errorf("saved cache = %+v, want the snapshot with its PR error", got)
	}
	m = send(t, m, keyPress("j")) // past the repo header onto #42
	out := render(m)
	if !strings.Contains(out, "gh: ok") {
		t.Errorf("footer is not ok after a PR view error:\n%s", out)
	}
	if !strings.Contains(out, "gh: Could not resolve to a PullRequest") {
		t.Errorf("detail lacks the PR error:\n%s", out)
	}
}

func TestSelectionStaysOnPaneWithoutSession(t *testing.T) {
	a, b := testPane("", mux.StatusIdle, "first"), testPane("", mux.StatusIdle, "second")
	a.PaneID, b.PaneID = "pa", "pb"
	fake := &mux.Fake{PanesVal: []mux.Pane{a, b}}
	m := send(t, New(testDeps(t, fake)), panesMsg{panes: fake.PanesVal}, keyPress("j"))
	want := m.(model).selected().Pane.PaneID
	m = send(t, m, panesMsg{seq: 1, panes: fake.PanesVal})
	if got := m.(model).selected().Pane.PaneID; got != want {
		t.Errorf("selection moved from %s to %s on reload", want, got)
	}
}

func TestLoadLocalFindsTranscriptOfLiveSessionWithoutEvents(t *testing.T) {
	state, projects := t.TempDir(), t.TempDir()
	write := func(sid, title string) {
		t.Helper()
		dir := filepath.Join(projects, "-work-example-app")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		line := `{"type":"custom-title","customTitle":"` + title + `"}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, sid+".jsonl"), []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("s1", "live without events")
	write("s2", "not in a pane")

	msg := loadLocal(state, projects, []string{"s1", "s3"}, nil, transcript.NewReader(), nil, 1)().(localMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	if got := msg.transcripts["s1"].CustomTitle; got != "live without events" {
		t.Errorf("s1 title = %q", got)
	}
	if _, ok := msg.transcripts["s2"]; ok {
		t.Error("looked up the transcript of a session that is not in a pane")
	}
	if _, ok := msg.transcripts["s3"]; ok {
		t.Error("s3 has no transcript file but got one")
	}
}

func TestNewPaneSessionReloadsLocal(t *testing.T) {
	projects := t.TempDir()
	dir := filepath.Join(projects, "-work-example-app")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"custom-title","customTitle":"from transcript"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "s1.jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &mux.Fake{PanesVal: []mux.Pane{testPane("s1", mux.StatusIdle, "1")}}
	d := testDeps(t, fake)
	d.ProjectsDir = projects
	m := send(t, New(d), localMsg{})
	m, cmd := m.Update(panesMsg{panes: fake.PanesVal})
	m = send(t, m, runAll(cmd)...)
	if out := render(m); !strings.Contains(out, "from transcript") {
		t.Errorf("title from the transcript of a session without events not shown:\n%s", out)
	}
}

func TestTUIWorktreePromptKeepsWarningOnNarrowScreen(t *testing.T) {
	wt := "/work/example/" + strings.Repeat("very-long-worktree-name-", 6) + "app"
	d := testDeps(t, &mux.Fake{})
	d.Git = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch {
		case slices.Contains(args, "--git-dir"):
			return []byte("/work/example/app/.git/worktrees/x\n"), nil
		case slices.Contains(args, "--git-common-dir"):
			return []byte("/work/example/app/.git\n"), nil
		case slices.Contains(args, "--ignored"):
			return []byte("!! .env\n!! node_modules/\n!! debug.log\n"), nil
		}
		return nil, nil
	}
	row := board.Row{SessionID: "s1", Title: "work", CWD: wt, PR: &gh.PR{URL: pr42URL, State: "MERGED"}}
	m, cmd := send(t, New(d), tea.WindowSizeMsg{Width: 80, Height: 20}).Update(closeMsg{row: row})
	m = send(t, m, runAll(cmd)...)
	lines := strings.Split(render(m), "\n")
	for _, want := range []string{"3 ignored entries (e.g. .env) will be deleted.", "y remove  any other key keep"} {
		if !slices.Contains(lines, want) {
			t.Errorf("prompt lacks the line %q in full:\n%s", want, strings.Join(lines, "\n"))
		}
	}
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 80 {
			t.Errorf("line wider than 80 (%d): %q", w, l)
		}
	}
}

func TestTUIWorktreeInUseByAnotherPane(t *testing.T) {
	const wt = "/work/example/app-feature"
	for _, tc := range []struct {
		name   string
		cwd    string
		offers bool
	}{
		{"same dir", wt, false},
		{"subdir", wt + "/internal", false},
		{"sibling with prefix", wt + "-2", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			closedPane := testPane("s1", mux.StatusIdle, "work")
			closedPane.CWD = wt
			other := testPane("s2", mux.StatusIdle, "other")
			other.CWD = tc.cwd
			fake := &mux.Fake{PanesVal: []mux.Pane{closedPane, other}}
			d := testDeps(t, fake)
			d.Git = func(_ context.Context, _ string, args ...string) ([]byte, error) {
				switch {
				case slices.Contains(args, "--git-dir"):
					return []byte("/work/example/app/.git/worktrees/app-feature\n"), nil
				case slices.Contains(args, "--git-common-dir"):
					return []byte("/work/example/app/.git\n"), nil
				}
				return nil, nil
			}
			row := board.Row{SessionID: "s1", Title: "work", CWD: wt, Pane: &closedPane, PR: &gh.PR{URL: pr42URL, State: "MERGED"}}
			m := send(t, New(d), tea.WindowSizeMsg{Width: 120, Height: 20}, panesMsg{panes: fake.PanesVal})
			m, cmd := m.Update(closeMsg{row: row})
			// Only the worktree check: the pane reload would drop the closed pane.
			for _, msg := range runAll(cmd) {
				if wm, ok := msg.(worktreeMsg); ok {
					m = send(t, m, wm)
				}
			}
			out := render(m)
			if offered := strings.Contains(out, "Remove worktree?"); offered != tc.offers {
				t.Fatalf("offered removal = %v, want %v:\n%s", offered, tc.offers, out)
			}
			if !tc.offers && !strings.Contains(out, "worktree kept: in use by another session") {
				t.Errorf("view lacks the in-use notice:\n%s", out)
			}
		})
	}
}

func TestLoadLocalResolvesWorktreeRepos(t *testing.T) {
	dir := t.TempDir()
	if err := events.Append(dir, events.Event{
		TS: t0, Event: "SessionStart", SessionID: "s1", CWD: "/src/app/.claude/worktrees/pr-42",
	}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	git := func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls++
		want := []string{"git", "-C", "/src/app", "remote", "get-url", "origin"}
		if got := append([]string{name}, args...); !slices.Equal(got, want) {
			t.Errorf("ran %v, want %v", got, want)
		}
		return []byte("https://github.com/example/app.git\n"), nil
	}
	cache := repo.NewCache(git)
	for range 2 {
		msg := loadLocal(dir, "", nil, nil, transcript.NewReader(), cache, 1)().(localMsg)
		if want := map[string]string{"/src/app": "example/app"}; !maps.Equal(msg.repos, want) {
			t.Errorf("repos = %v, want %v", msg.repos, want)
		}
	}
	if calls != 1 {
		t.Errorf("git ran %d times, want 1", calls)
	}
}

func TestLoadLocalResolvesPaneWorktreeRepos(t *testing.T) {
	git := func(context.Context, string, ...string) ([]byte, error) {
		return []byte("git@github.com:example/app.git\n"), nil
	}
	msg := loadLocal(t.TempDir(), "", nil, []string{"/src/app/.claude/worktrees/pr-42/sub", "/src/other"},
		transcript.NewReader(), repo.NewCache(git), 1)().(localMsg)
	if want := map[string]string{"/src/app": "example/app"}; !maps.Equal(msg.repos, want) {
		t.Errorf("repos = %v, want %v", msg.repos, want)
	}
}

func TestPaneCWDsIncludeForeground(t *testing.T) {
	m := model{panes: []mux.Pane{{CWD: "/src/app", ForegroundCWD: "/src/app/.claude/worktrees/pr-42"}, {}}}
	want := []string{"/src/app", "/src/app/.claude/worktrees/pr-42"}
	if got := m.paneCWDs(); !slices.Equal(got, want) {
		t.Errorf("paneCWDs = %v, want %v", got, want)
	}
}

// startDeps is a board inside Herdr with a pane in w1 working in /src/app, a
// clone of example/app, and PR 42 waiting for review without a tab.
func startDeps(t *testing.T) (Deps, *mux.Fake) {
	t.Helper()
	pane := mux.Pane{PaneID: "p1", TabID: "t1", WorkspaceID: "w1", CWD: "/src/app", SessionID: "s1", Status: mux.StatusIdle}
	fake := &mux.Fake{PanesVal: []mux.Pane{pane}, OpenPane: mux.Pane{PaneID: "p9", TabID: "t9", WorkspaceID: "w1"}}
	d := testDeps(t, fake)
	d.Git = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] != "-C" || args[1] != "/src/app" {
			return nil, errors.New("not a git repository")
		}
		switch args[2] {
		case "rev-parse":
			return []byte("/src/app/.git\n"), nil
		case "remote":
			return []byte("git@github.com:example/app.git\n"), nil
		}
		return nil, errors.New("unexpected git " + strings.Join(args, " "))
	}
	d.LookPath = func(string) (string, error) { return "", errors.New("not found") }
	return d, fake
}

// selectPR moves the selection to the row of url, searching from the top.
func selectPR(t *testing.T, m tea.Model, url string) tea.Model {
	t.Helper()
	for range 20 {
		m = send(t, m, keyPress("k"))
	}
	for range 20 {
		if r := m.(model).selected(); r.PR != nil && r.PR.URL == url {
			return m
		}
		m = send(t, m, keyPress("j"))
	}
	t.Fatalf("no row for %s", url)
	return m
}

func startBoard(t *testing.T, d Deps, fake *mux.Fake) tea.Model {
	t.Helper()
	m := send(t, New(d), panesMsg{panes: fake.PanesVal}, cacheMsg{snap: snapshot(t0, []string{pr42URL}, queuedPR(42))})
	return selectPR(t, m, pr42URL)
}

// enter presses Enter and applies every message its command produces.
func enter(t *testing.T, m tea.Model) tea.Model {
	t.Helper()
	m, cmd := m.Update(keyPress("enter"))
	return send(t, m, runAll(cmd)...)
}

func TestEnterStartsTab(t *testing.T) {
	d, fake := startDeps(t)
	enter(t, startBoard(t, d, fake))
	want := []mux.OpenSpec{{WorkspaceID: "w1", CWD: "/src/app", Label: "#42", Command: "claude -w '#42'"}}
	if !slices.Equal(fake.Opened, want) {
		t.Errorf("Opened = %+v, want %+v", fake.Opened, want)
	}
}

func TestEnterTwiceOpensOnce(t *testing.T) {
	d, fake := startDeps(t)
	m, first := startBoard(t, d, fake).Update(keyPress("enter"))
	m, second := m.Update(keyPress("enter"))
	if second != nil {
		t.Error("second Enter while starting returned a command")
	}
	if out := render(m); !strings.Contains(out, "starting #42…") {
		t.Errorf("footer lacks the starting notice:\n%s", out)
	}
	runAll(first)
	if len(fake.Opened) != 1 {
		t.Errorf("Opened %d tabs, want 1", len(fake.Opened))
	}
}

func TestEnterFocusesStartedTab(t *testing.T) {
	d, fake := startDeps(t)
	m := enter(t, startBoard(t, d, fake))
	enter(t, m)
	if !slices.Contains(fake.Calls, "focus t9") {
		t.Errorf("Calls = %v, want focus t9", fake.Calls)
	}
	if len(fake.Opened) != 1 {
		t.Errorf("Opened %d tabs, want 1", len(fake.Opened))
	}
}

func TestEnterReopensClosedStartedTab(t *testing.T) {
	d, fake := startDeps(t)
	m := enter(t, startBoard(t, d, fake))
	fake.FocusErr = map[string]error{"t9": errors.New("no such tab")}
	enter(t, m)
	if len(fake.Opened) != 2 {
		t.Errorf("Opened %d tabs, want 2", len(fake.Opened))
	}
}

func TestEnterNoCloneOpensBrowser(t *testing.T) {
	d, fake := startDeps(t)
	fake.PanesVal = nil
	var opened []string
	d.OpenURL = func(u string) error { opened = append(opened, u); return nil }
	m := enter(t, startBoard(t, d, fake))
	if !slices.Equal(opened, []string{pr42URL}) {
		t.Errorf("opened = %v, want [%s]", opened, pr42URL)
	}
	if len(fake.Opened) != 0 {
		t.Errorf("Opened = %+v, want none", fake.Opened)
	}
	if out := render(m); !strings.Contains(out, "no local clone of example/app") {
		t.Errorf("footer lacks the no-clone notice:\n%s", out)
	}
}

func TestEnterStartErrorShown(t *testing.T) {
	d, fake := startDeps(t)
	fake.OpenPane, fake.OpenErr = mux.Pane{}, errors.New("herdr down")
	m := enter(t, startBoard(t, d, fake))
	if out := render(m); !strings.Contains(out, "herdr down") {
		t.Errorf("footer lacks the error:\n%s", out)
	}
	// Not remembered: the next Enter tries again instead of focusing.
	fake.OpenErr = nil
	enter(t, m)
	if len(fake.Opened) != 2 {
		t.Errorf("Opened %d tabs, want 2", len(fake.Opened))
	}
}

func TestStartedForgottenWhenLinkedIgnoringCase(t *testing.T) {
	m := model{
		started: map[string]mux.Pane{pr42URL: {TabID: "t9"}},
		rows: []board.Row{{
			Pane: &mux.Pane{PaneID: "p9"},
			PR:   &gh.PR{URL: "https://github.com/Example/App/pull/42"},
		}},
	}
	m.forgetLinkedStarts()
	if len(m.started) != 0 {
		t.Errorf("started = %v, want empty", m.started)
	}
}
