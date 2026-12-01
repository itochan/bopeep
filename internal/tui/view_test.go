package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/itochan/bopeep/internal/board"
	"github.com/itochan/bopeep/internal/mux"
)

func TestViewGroupsColumns(t *testing.T) {
	fake := &mux.Fake{PanesVal: []mux.Pane{
		testPane("s1", mux.StatusBlocked, "blocked-one"),
		testPane("s2", mux.StatusWorking, "working-one"),
		testPane("s3", mux.StatusIdle, "idle-one"),
	}}
	m := send(t, New(testDeps(t, fake)), panesMsg{panes: fake.PanesVal})
	out := render(m)

	needs := strings.Index(out, "NEEDS YOU (1)")
	working := strings.Index(out, "WORKING (1)")
	idle := strings.Index(out, "IDLE (1)")
	if needs < 0 || working < 0 || idle < 0 {
		t.Fatalf("missing column header:\n%s", out)
	}
	if needs >= working || working >= idle {
		t.Errorf("headers out of order (needs=%d working=%d idle=%d):\n%s", needs, working, idle, out)
	}
	for _, empty := range []string{"WAITING ON OTHERS", "CLEANUP"} {
		if strings.Contains(out, empty) {
			t.Errorf("empty column %q is shown:\n%s", empty, out)
		}
	}
}

func TestViewJapaneseWidth(t *testing.T) {
	d := testDeps(t, nil)
	d.Now = fixedNow(t0.Add(3 * time.Minute))
	m := New(d).(model)
	m.rows = []board.Row{
		{Column: board.NeedsYou, SessionID: "s1", Title: "設計の相談", Detail: "detail-a", Since: t0, Mark: "?"},
		{Column: board.NeedsYou, SessionID: "s2", Title: "api-fix", Detail: "detail-b", Since: t0, Mark: "?"},
	}
	out := render(m)

	// col is the display cell where sub starts on the line holding title.
	col := func(title, sub string) int {
		t.Helper()
		line := lineWith(t, out, title)
		i := strings.LastIndex(line, sub)
		if i < 0 {
			t.Fatalf("no %q in line %q", sub, line)
		}
		return lipgloss.Width(line[:i])
	}
	if ja, en := col("設計の相談", "detail-a"), col("api-fix", "detail-b"); ja != en {
		t.Errorf("detail column differs: japanese title at %d, ascii title at %d:\n%s", ja, en, out)
	}
	if ja, en := col("設計の相談", "3m"), col("api-fix", "3m"); ja != en {
		t.Errorf("age column differs: japanese title at %d, ascii title at %d:\n%s", ja, en, out)
	}
}

func TestNoMux(t *testing.T) {
	m := New(testDeps(t, nil))
	_ = m.Init()
	m = send(t, m,
		panesTickMsg{},
		keyPress("enter"),
		keyPress("j"),
		keyPress("r"),
	)
	if out := render(m); !strings.Contains(out, "herdr: not detected") {
		t.Errorf("footer lacks herdr notice:\n%s", out)
	}
}

func TestClosedDetailShowsResume(t *testing.T) {
	m := send(t, New(testDeps(t, nil)),
		localMsg{closed: closedRecords("s9", pr42URL)},
		cacheMsg{snap: snapshot(t0, nil, newCommitsPR(42))},
	)
	out := render(m)
	for _, want := range []string{
		"claude --resume s9",
		"cd /work/example/app && claude --resume s9",
		pr42URL,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("detail lacks %q:\n%s", want, out)
		}
	}
}

func TestViewFooterOK(t *testing.T) {
	d := testDeps(t, nil)
	d.Now = fixedNow(t0.Add(2 * time.Minute))
	m := send(t, New(d), cacheMsg{snap: snapshot(t0, nil)})
	out := render(m)
	if !strings.Contains(out, "gh: ok (2m ago)") {
		t.Errorf("footer lacks gh ok status:\n%s", out)
	}
	if !strings.Contains(out, "Enter focus  r refresh  q quit") {
		t.Errorf("footer lacks key help:\n%s", out)
	}
}

func TestAge(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{30 * time.Second, "now"},
		{3 * time.Minute, "3m"},
		{2*time.Hour + 5*time.Minute, "2h"},
		{26 * time.Hour, "1d"},
	} {
		if got := age(t0.Add(tc.d), t0); got != tc.want {
			t.Errorf("age(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
	if got := age(t0, time.Time{}); got != "" {
		t.Errorf("age(zero) = %q, want empty", got)
	}
}

func TestViewScrollsToSelection(t *testing.T) {
	fake := &mux.Fake{}
	for _, sid := range []string{"s1", "s2", "s3", "s4", "s5", "s6"} {
		fake.PanesVal = append(fake.PanesVal, testPane(sid, mux.StatusIdle, "title-"+sid))
	}
	m := send(t, New(testDeps(t, fake)),
		tea.WindowSizeMsg{Width: 80, Height: 5},
		panesMsg{panes: fake.PanesVal},
	)
	for range 5 {
		m = send(t, m, keyPress("j"))
	}
	sel := m.(model).selected()
	out := render(m)
	if got := strings.Count(out, "\n") + 1; got > 5 {
		t.Errorf("view has %d lines, want at most the terminal height 5:\n%s", got, out)
	}
	if !strings.Contains(out, sel.Title) {
		t.Errorf("selected row %q scrolled out of view:\n%s", sel.Title, out)
	}
}
