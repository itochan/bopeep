package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/itochan/bopeep/internal/closed"
	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/gh"
	"github.com/itochan/bopeep/internal/mux"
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
	m := send(t, New(d), cacheMsg{snap: snapshot(t0, []string{pr42URL}, queuedPR(42))})

	_, cmd := m.Update(keyPress("enter"))
	runCmd(cmd)
	if !slices.Equal(opened, []string{pr42URL}) {
		t.Errorf("opened = %v, want [%s]", opened, pr42URL)
	}
}

func TestEnterErrorShownInFooter(t *testing.T) {
	d := testDeps(t, nil)
	d.OpenURL = func(string) error { return errors.New("no browser") }
	m := send(t, New(d), cacheMsg{snap: snapshot(t0, []string{pr42URL}, queuedPR(42))})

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

	msg, ok := loadLocal(dir, transcript.NewReader(), 3)().(localMsg)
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
