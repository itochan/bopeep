package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/itochan/bopeep/internal/board"
	"github.com/itochan/bopeep/internal/closed"
	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/gh"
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
		keyPress("x"),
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
	if !strings.Contains(out, "Enter focus  x close  r refresh  q quit") {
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

func TestViewFitsTerminalInGHErrorState(t *testing.T) {
	for _, width := range []int{80, 40, 30} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			const height = 8
			d := testDeps(t, nil)
			d.Now = fixedNow(t0.Add(12 * time.Minute))
			d.OpenURL = func(string) error { return errors.New(strings.Repeat("browser failed ", 10)) }
			failed := gh.Snapshot{Err: strings.Repeat("gh search prs: HTTP 502 ", 10)}
			m := send(t, New(d),
				tea.WindowSizeMsg{Width: width, Height: height},
				localMsg{closed: []closed.Record{{
					TS: t0, SessionID: "s9", Title: strings.Repeat("長いタイトル", 10),
					CWD: "/work/example/" + strings.Repeat("deep/", 20) + "app", PRURL: pr43URL,
				}}},
				cacheMsg{snap: snapshot(t0, []string{pr42URL}, queuedPR(42), newCommitsPR(43))},
				fetchMsg{snap: failed},
			)
			m, cmd := m.Update(keyPress("enter")) // OpenURL fails: the notice shows
			m = send(t, m, runCmd(cmd))

			if mm := m.(model); mm.failed == nil || mm.notice == "" {
				t.Fatal("not in the gh-error state with a notice")
			}
			out := render(m)
			lines := strings.Split(out, "\n")
			if len(lines) > height {
				t.Errorf("%d lines, want at most %d:\n%s", len(lines), height, out)
			}
			for _, l := range lines {
				if w := lipgloss.Width(l); w > width {
					t.Errorf("line is %d cells wide, want at most %d: %q", w, width, l)
				}
			}
			for _, want := range []string{"gh: error: gh", "Enter focus"} {
				if !strings.Contains(out, want) {
					t.Errorf("view lacks %q:\n%s", want, out)
				}
			}
			if width >= 40 && !strings.Contains(out, keyHelp) {
				t.Errorf("view lacks the key help %q:\n%s", keyHelp, out)
			}
			if width >= 80 {
				for _, want := range []string{"gh search prs: HTTP 502", "(cache 12m ago)", "q quit   herdr: not detected  browser failed"} {
					if !strings.Contains(out, want) {
						t.Errorf("view lacks %q:\n%s", want, out)
					}
				}
			}
		})
	}
}

func TestCleanStripsControls(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"\x1b]8;;http://x\x1b\\hi\x1b[31m", "hi"},
		{"a\x1b]0;title\x07b", "ab"},
		{"a\x1bPq#0\x1b\\b", "ab"},
		{"a\x1b(Bb\x1bMc", "abc"},
		{"a\u009b31mb\u009d8;;x\u009cc", "abc"},
		{"a\x00b\x7fc\u0085d\x08e", "abcde"},
		{"tab\there\nnew  line", "tab here new line"},
		{"日本語 ok", "日本語 ok"},
		{"trailing esc\x1b", "trailing esc"},
		{"a\x1b\x1b[31mb", "ab"},
	} {
		if got := clean(tc.in); got != tc.want {
			t.Errorf("clean(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAgentTextCannotInjectEscapes(t *testing.T) {
	const evil = "\x1b]8;;http://x\x1b\\hi\x1b[31m"
	p := testPane("s1", mux.StatusIdle, "1")
	p.CWD = "/work/example/app" + evil
	m := send(t, New(testDeps(t, &mux.Fake{})),
		tea.WindowSizeMsg{Width: 120, Height: 20},
		panesMsg{panes: []mux.Pane{p}},
		localMsg{events: map[string][]events.Event{"s1": {
			{TS: t0, Event: events.EventTitle, SessionID: "s1", Text: "title" + evil},
			{TS: t0, Event: events.EventAsk, SessionID: "s1", Text: "ask" + evil},
		}}},
	)
	out := render(m)
	if strings.ContainsAny(out, "\x07\u009b\u009c\u009d") || strings.Contains(out, "]8;;") || strings.Contains(out, "\x1b[31m") {
		t.Errorf("agent text reached the screen with its escapes: %q", out)
	}
	for _, want := range []string{"titlehi", "ask: askhi", "/work/example/apphi"} {
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %q: %q", want, out)
		}
	}
}

func TestResumeQuotesCWD(t *testing.T) {
	recs := []closed.Record{{TS: t0, SessionID: "s9", CWD: "/work/example/bob's app", Title: "closed work", PRURL: pr42URL}}
	m := send(t, New(testDeps(t, nil)),
		tea.WindowSizeMsg{Width: 120, Height: 20},
		localMsg{closed: recs},
		cacheMsg{snap: snapshot(t0, nil, newCommitsPR(42))},
	)
	want := `cd '/work/example/bob'\''s app' && claude --resume s9`
	if out := render(m); !strings.Contains(out, want) {
		t.Errorf("resume line lacks %q:\n%s", want, out)
	}
}

func TestTitleColumnGrowsWithTerminal(t *testing.T) {
	long := "PLGGTM-616: shinbara.ivry.jp CloudFront setup" // 46 cells
	rows := []board.Row{
		{Column: board.NeedsYou, SessionID: "s1", Title: long, Detail: "detail-a", Since: t0, Mark: "?"},
		{Column: board.NeedsYou, SessionID: "s2", Title: "short", Detail: "detail-b", Since: t0, Mark: "?"},
	}
	at := func(width int) string {
		m := New(testDeps(t, nil)).(model)
		m.width, m.height = width, 20
		m.rows = rows
		return render(m)
	}

	// A wide terminal shows the whole title, and details stay in one column.
	out := at(160)
	if !strings.Contains(out, long) {
		t.Errorf("title %q is cut at width 160:\n%s", long, out)
	}
	da, db := cellOf(t, out, "detail-a"), cellOf(t, out, "detail-b")
	if da != db {
		t.Errorf("detail column differs: %d and %d:\n%s", da, db, out)
	}

	// The column is no wider than the longest title needs.
	if want := len("  ? ") + len(long) + 2; da != want {
		t.Errorf("detail starts at %d, want %d:\n%s", da, want, out)
	}

	// A narrow terminal still cuts the title and keeps room for the detail.
	out = at(80)
	if strings.Contains(out, long) {
		t.Errorf("title %q is not cut at width 80:\n%s", long, out)
	}
	if !strings.Contains(out, "detail-a") {
		t.Errorf("detail is pushed out at width 80:\n%s", out)
	}
}

func TestTitleColumnKeepsMinimum(t *testing.T) {
	m := New(testDeps(t, nil)).(model)
	m.width, m.height = 160, 20
	m.rows = []board.Row{{Column: board.NeedsYou, SessionID: "s1", Title: "short", Detail: "detail-a", Since: t0, Mark: "?"}}
	out := render(m)
	if got, want := cellOf(t, out, "detail-a"), len("  ? ")+minTitleWidth+2; got != want {
		t.Errorf("detail starts at %d, want %d:\n%s", got, want, out)
	}
}

// cellOf is the display cell where sub starts on the line holding it.
func cellOf(t *testing.T, out, sub string) int {
	t.Helper()
	line := lineWith(t, out, sub)
	before, _, _ := strings.Cut(line, sub)
	return lipgloss.Width(before)
}

const lib7URL = "https://github.com/other/lib/pull/7"

func lib7() gh.PR {
	return gh.PR{
		URL: lib7URL, Repo: "other/lib", Number: 7, Title: "Lib fix", Author: "carol",
		State: "OPEN", HeadOID: "h1", RequestedMe: true,
	}
}

// waitingAuthorPR is a PR in example/app that the viewer reviewed and whose
// author must fix it: it sits in WAITING ON OTHERS.
func waitingAuthorPR(n int) gh.PR {
	return gh.PR{
		URL: prURL(n), Repo: "example/app", Number: n, Author: "bob",
		State: "OPEN", HeadOID: "h1", MyReview: &gh.Review{State: "CHANGES_REQUESTED", CommitOID: "h1"},
	}
}

// moveTo presses j until the selected line contains sub.
func moveTo(t *testing.T, m tea.Model, sub string) tea.Model {
	t.Helper()
	for range 20 {
		if strings.Contains(selectedLine(m), sub) {
			return m
		}
		m = send(t, m, keyPress("j"))
	}
	t.Fatalf("no selectable line contains %q:\n%s", sub, render(m))
	return m
}

// selectedLine is the rendered body line of the selection, without styling.
func selectedLine(m tea.Model) string {
	mm := m.(model)
	mm.height = 0
	ls := mm.lines()
	n := -1
	for _, l := range ls {
		if l.selectable() {
			n++
		}
		if n == mm.cursor && l.selectable() {
			return mm.lineText(l, mm.titleWidth(), false)
		}
	}
	return ""
}

func TestReviewRowsGroupedByRepo(t *testing.T) {
	m := send(t, New(testDeps(t, nil)),
		tea.WindowSizeMsg{Width: 100, Height: 20},
		cacheMsg{snap: snapshot(t0, []string{lib7URL, pr42URL}, lib7(), queuedPR(42))},
	)
	out := render(m)
	app, lib := strings.Index(out, "▾ example/app (1)"), strings.Index(out, "▾ other/lib (1)")
	if app < 0 || lib < 0 || app > lib {
		t.Fatalf("repo headers missing or out of order (app=%d lib=%d):\n%s", app, lib, out)
	}
	row := lineWith(t, out, "#42")
	if !strings.HasPrefix(row, "    ? #42") {
		t.Errorf("grouped row is not indented under its header: %q", row)
	}
	if i := strings.Index(out, "#42"); i < app || i > lib {
		t.Errorf("#42 is not under example/app:\n%s", out)
	}
	if !strings.Contains(lineWith(t, out, "#7"), "#7 Lib fix") {
		t.Errorf("row lacks its PR title:\n%s", out)
	}
}

func TestEnterFoldsRepoGroup(t *testing.T) {
	m := send(t, New(testDeps(t, nil)),
		tea.WindowSizeMsg{Width: 100, Height: 20},
		cacheMsg{snap: snapshot(t0, []string{lib7URL, pr42URL}, lib7(), queuedPR(42))},
	)
	m = moveTo(t, m, "example/app")
	if out := render(m); !strings.Contains(out, "Enter fold  x close") {
		t.Errorf("key help does not say Enter folds the header:\n%s", out)
	}
	m, cmd := m.Update(keyPress("enter"))
	if cmd != nil {
		runCmd(cmd) // OpenURL fails the test if called
	}
	out := render(m)
	if !strings.Contains(out, "▸ example/app (1)") || strings.Contains(out, "#42") {
		t.Errorf("example/app is not folded:\n%s", out)
	}
	if !strings.Contains(out, "NEEDS YOU (2)") {
		t.Errorf("column count changed when folding:\n%s", out)
	}
	if !strings.Contains(out, "#7") {
		t.Errorf("folding example/app hid other/lib:\n%s", out)
	}
	if !strings.Contains(selectedLine(m), "example/app") {
		t.Errorf("cursor left the folded header: %q", selectedLine(m))
	}
	if !strings.Contains(out, "Enter unfold  x close") {
		t.Errorf("key help does not say Enter unfolds the header:\n%s", out)
	}

	m = send(t, m, keyPress("enter"))
	if out := render(m); !strings.Contains(out, "▾ example/app (1)") || !strings.Contains(out, "#42") {
		t.Errorf("example/app did not unfold:\n%s", out)
	}
}

func TestFoldKeepsCursorOnHeaderAfterRefresh(t *testing.T) {
	snap := snapshot(t0, []string{lib7URL, pr42URL}, lib7(), queuedPR(42))
	m := send(t, New(testDeps(t, nil)), tea.WindowSizeMsg{Width: 100, Height: 20}, cacheMsg{snap: snap})
	m = moveTo(t, m, "#42")
	m = send(t, m, keyPress("k")) // onto the example/app header
	m = send(t, m, keyPress("enter"))
	snap.FetchedAt = t0.Add(time.Minute)
	m = send(t, m, fetchMsg{snap: snap})
	if got := selectedLine(m); !strings.Contains(got, "▸ example/app") {
		t.Errorf("selection after refresh = %q, want the folded example/app header", got)
	}
}

func TestFoldedRowLandsOnHeader(t *testing.T) {
	// #42 is selected in NEEDS YOU, then moves to WAITING ON OTHERS, where its
	// repo's group is folded: the selection goes to that group's header.
	m := send(t, New(testDeps(t, nil)),
		tea.WindowSizeMsg{Width: 100, Height: 20},
		cacheMsg{snap: snapshot(t0, []string{pr42URL, lib7URL}, queuedPR(42), waitingAuthorPR(43), lib7())},
	)
	m = moveTo(t, m, "#43")
	m = send(t, m, keyPress("k"), keyPress("enter")) // fold WAITING ON OTHERS' example/app
	for range 5 {
		m = send(t, m, keyPress("k"))
	}
	m = moveTo(t, m, "#42")
	m = send(t, m, fetchMsg{snap: snapshot(t0.Add(time.Minute), []string{lib7URL}, waitingAuthorPR(42), waitingAuthorPR(43), lib7())})
	if got := selectedLine(m); !strings.Contains(got, "▸ example/app (2)") {
		t.Errorf("selection = %q, want the folded example/app header:\n%s", got, render(m))
	}
}

func TestSelectedRowGoneClamps(t *testing.T) {
	m := send(t, New(testDeps(t, nil)),
		tea.WindowSizeMsg{Width: 100, Height: 20},
		cacheMsg{snap: snapshot(t0, []string{lib7URL, pr42URL}, lib7(), queuedPR(42))},
	)
	m = moveTo(t, m, "#7")
	m = send(t, m, fetchMsg{snap: snapshot(t0.Add(time.Minute), nil)})
	mm := m.(model)
	if mm.cursor != 0 || mm.selected().Title != "" {
		t.Errorf("cursor = %d, selected = %+v; want 0 and none", mm.cursor, mm.selected())
	}
	_ = render(m)
	for _, k := range []string{"j", "k", "enter", "x"} {
		m = send(t, m, keyPress(k)) // must not panic on an empty board
	}
}

func TestSameRepoTwoColumnsFoldIndependently(t *testing.T) {
	m := send(t, New(testDeps(t, nil)),
		tea.WindowSizeMsg{Width: 100, Height: 20},
		cacheMsg{snap: snapshot(t0, []string{pr42URL}, queuedPR(42), waitingAuthorPR(43))},
	)
	m = moveTo(t, m, "example/app")
	m = send(t, m, keyPress("enter"))
	out := render(m)
	if strings.Contains(out, "#42") || !strings.Contains(out, "#43") {
		t.Errorf("folding NEEDS YOU's example/app should hide #42 only:\n%s", out)
	}
}

func TestGroupedDetailAligned(t *testing.T) {
	fake := &mux.Fake{PanesVal: []mux.Pane{testPane("s1", mux.StatusBlocked, "session-one")}}
	m := send(t, New(testDeps(t, fake)),
		tea.WindowSizeMsg{Width: 120, Height: 20},
		panesMsg{panes: fake.PanesVal},
		cacheMsg{snap: snapshot(t0, []string{pr42URL}, queuedPR(42))},
	)
	out := render(m)
	if a, b := cellOf(t, out, "blocked"), cellOf(t, out, "review #42"); a != b {
		t.Errorf("detail column differs: session %d, grouped %d:\n%s", a, b, out)
	}
}

func TestGroupFitsNarrowTerminal(t *testing.T) {
	pr := queuedPR(42)
	pr.Repo = "an-organisation-with-a-long-name/and-a-long-repository"
	m := send(t, New(testDeps(t, nil)),
		tea.WindowSizeMsg{Width: 20, Height: 20},
		cacheMsg{snap: snapshot(t0, []string{pr42URL}, pr)},
	)
	for l := range strings.SplitSeq(render(m), "\n") {
		if w := lipgloss.Width(l); w > 20 {
			t.Errorf("line is %d cells wide, over 20: %q", w, l)
		}
	}
}

func TestKeyHelpStartOnTablessRow(t *testing.T) {
	d, fake := startDeps(t)
	m := startBoard(t, d, fake)
	if out := render(m); !strings.Contains(out, "Enter start  x close") {
		t.Errorf("key help does not say Enter starts a tab:\n%s", out)
	}
	for range 20 {
		if m.(model).selected().Pane != nil {
			break
		}
		m = send(t, m, keyPress("j"))
	}
	if out := render(m); !strings.Contains(out, "Enter focus  x close") {
		t.Errorf("key help on a tab row does not say focus:\n%s", out)
	}
}
