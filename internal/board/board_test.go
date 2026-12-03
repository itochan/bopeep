package board

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/itochan/bopeep/internal/closed"
	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/gh"
	"github.com/itochan/bopeep/internal/mux"
	"github.com/itochan/bopeep/internal/transcript"
)

var t0 = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

const (
	pr7URL = "https://github.com/example/app/pull/7"
	pr9URL = "https://github.com/example/app/pull/9"
)

func pane(sid string, st mux.Status, label string) mux.Pane {
	return mux.Pane{
		PaneID: "p-" + sid, TabID: "t-" + sid, WorkspaceID: "w1",
		CWD: "/work/example/app", TabLabel: label, SessionID: sid, Status: st,
	}
}

func ev(sid, name string, sec int) events.Event {
	return events.Event{TS: t0.Add(time.Duration(sec) * time.Second), Event: name, SessionID: sid}
}

func withText(e events.Event, text string) events.Event { e.Text = text; return e }

func withLink(e events.Event, link string) events.Event { e.Link = link; return e }

func pr7(state, author, head string, review *gh.Review, requested bool) gh.PR {
	return gh.PR{
		URL: pr7URL, Repo: "example/app", Number: 7, Author: author, State: state,
		HeadOID: head, MyReview: review, RequestedMe: requested,
	}
}

type summary struct {
	Title  string
	Column Column
	Detail string
	Closed bool
}

func summarize(rows []Row) []summary {
	out := []summary{}
	for _, r := range rows {
		out = append(out, summary{r.Title, r.Column, r.Detail, r.Closed != nil})
	}
	return out
}

func TestCompute(t *testing.T) {
	link7 := withLink(ev("s1", events.EventLink, 1), pr7URL)
	reviewed := &gh.Review{State: "COMMENTED", CommitOID: "aaa"}
	tests := []struct {
		name string
		in   Input
		want []summary
	}{
		{
			name: "1 herdr blocked",
			in:   Input{Panes: []mux.Pane{pane("s1", mux.StatusBlocked, "api")}},
			want: []summary{{"api", NeedsYou, "blocked", false}},
		},
		{
			name: "2 ask without later prompt",
			in: Input{
				Panes:  []mux.Pane{pane("s1", mux.StatusIdle, "api")},
				Events: map[string][]events.Event{"s1": {withText(ev("s1", events.EventAsk, 1), "x?")}},
			},
			want: []summary{{"api", NeedsYou, "ask: x?", false}},
		},
		{
			name: "3 ask answered by a prompt",
			in: Input{
				Panes: []mux.Pane{pane("s1", mux.StatusUnknown, "api")},
				Events: map[string][]events.Event{"s1": {
					withText(ev("s1", events.EventAsk, 1), "x?"),
					ev("s1", "UserPromptSubmit", 2),
				}},
			},
			want: []summary{{"api", Working, "working", false}},
		},
		{
			name: "4 working beats merged PR",
			in: Input{
				Panes:  []mux.Pane{pane("s1", mux.StatusWorking, "api")},
				Events: map[string][]events.Event{"s1": {link7}},
				GitHub: gh.Snapshot{PRs: map[string]gh.PR{pr7URL: pr7("MERGED", "bob", "aaa", nil, false)}},
			},
			want: []summary{{"api", Working, "working", false}},
		},
		{
			name: "5 idle with merged PR",
			in: Input{
				Panes:  []mux.Pane{pane("s1", mux.StatusIdle, "api")},
				Events: map[string][]events.Event{"s1": {link7}},
				GitHub: gh.Snapshot{PRs: map[string]gh.PR{pr7URL: pr7("MERGED", "bob", "aaa", nil, false)}},
			},
			want: []summary{{"api", Cleanup, "#7 merged", false}},
		},
		{
			name: "6a idle with new commits",
			in: Input{
				Panes:  []mux.Pane{pane("s1", mux.StatusIdle, "api")},
				Events: map[string][]events.Event{"s1": {link7}},
				GitHub: gh.Snapshot{PRs: map[string]gh.PR{pr7URL: pr7("OPEN", "bob", "bbb", reviewed, false)}},
			},
			want: []summary{{"api", NeedsYou, "#7 new commits", false}},
		},
		{
			name: "6b idle with re-request",
			in: Input{
				Panes:  []mux.Pane{pane("s1", mux.StatusIdle, "api")},
				Events: map[string][]events.Event{"s1": {link7}},
				GitHub: gh.Snapshot{PRs: map[string]gh.PR{pr7URL: pr7("OPEN", "bob", "aaa", reviewed, true)}},
			},
			want: []summary{{"api", NeedsYou, "#7 re-requested", false}},
		},
		{
			name: "7 PR only in the queue",
			in: Input{GitHub: gh.Snapshot{
				Queue: []string{pr9URL},
				PRs:   map[string]gh.PR{pr9URL: {URL: pr9URL, Repo: "example/app", Number: 9, State: "OPEN"}},
			}},
			want: []summary{{"#9", NeedsYou, "review #9 (not started)", false}},
		},
		{
			name: "7b queued PR with title",
			in: Input{GitHub: gh.Snapshot{
				Queue: []string{pr9URL},
				PRs:   map[string]gh.PR{pr9URL: {URL: pr9URL, Repo: "example/app", Number: 9, Title: " Fix login\n", State: "OPEN"}},
			}},
			want: []summary{{"#9 Fix login", NeedsYou, "review #9 (not started)", false}},
		},
		{
			name: "8 herdr done",
			in:   Input{Panes: []mux.Pane{pane("s1", mux.StatusDone, "api")}},
			want: []summary{{"api", NeedsYou, "done", false}},
		},
		{
			name: "9 wait on alice",
			in: Input{
				Panes: []mux.Pane{pane("s1", mux.StatusIdle, "api")},
				Events: map[string][]events.Event{"s1": {func() events.Event {
					e := withText(ev("s1", events.EventWait, 1), "fix")
					e.On = "alice"
					return e
				}()}},
			},
			want: []summary{{"api", WaitingOnOthers, "alice: fix", false}},
		},
		{
			name: "10 waiting on author bob",
			in: Input{
				Panes:  []mux.Pane{pane("s1", mux.StatusIdle, "api")},
				Events: map[string][]events.Event{"s1": {link7}},
				GitHub: gh.Snapshot{PRs: map[string]gh.PR{
					pr7URL: pr7("OPEN", "bob", "aaa", &gh.Review{State: "CHANGES_REQUESTED", CommitOID: "aaa"}, false),
				}},
			},
			want: []summary{{"api", WaitingOnOthers, "bob: fix", false}},
		},
		{
			name: "11 nothing",
			in:   Input{Panes: []mux.Pane{pane("s1", mux.StatusUnknown, "api")}},
			want: []summary{{"api", Idle, "", false}},
		},
		{
			name: "12 unknown status, last event Stop",
			in: Input{
				Panes: []mux.Pane{pane("s1", mux.StatusUnknown, "api")},
				Events: map[string][]events.Event{"s1": {
					ev("s1", "SessionStart", 1), ev("s1", "UserPromptSubmit", 2), ev("s1", "Stop", 3),
				}},
			},
			want: []summary{{"api", Idle, "", false}},
		},
		{
			name: "13 old session in the same pane is hidden",
			in: Input{
				Panes: []mux.Pane{pane("s2", mux.StatusIdle, "api")},
				Events: map[string][]events.Event{
					"s1": {
						withText(ev("s1", events.EventTitle, 1), "old"),
						withText(ev("s1", events.EventAsk, 2), "x?"),
					},
					"s2": {ev("s2", "SessionStart", 3)},
				},
			},
			want: []summary{{"api", Idle, "", false}},
		},
		{
			name: "14 closed session PR has new commits",
			in: Input{
				Closed: []closed.Record{{TS: t0, SessionID: "s0", CWD: "/work/example/app", Title: "old work", PRURL: pr7URL}},
				GitHub: gh.Snapshot{PRs: map[string]gh.PR{pr7URL: pr7("OPEN", "bob", "bbb", reviewed, false)}},
			},
			want: []summary{{"old work", NeedsYou, "#7 new commits", true}},
		},
		{
			name: "15 PR linked to a session gets no tabless row",
			in: Input{
				Panes:  []mux.Pane{pane("s1", mux.StatusIdle, "api")},
				Events: map[string][]events.Event{"s1": {link7}},
				GitHub: gh.Snapshot{
					Queue: []string{pr7URL},
					PRs:   map[string]gh.PR{pr7URL: pr7("OPEN", "bob", "aaa", nil, true)},
				},
			},
			want: []summary{{"api", Idle, "", false}},
		},
		{
			name: "closed PR",
			in: Input{
				Panes:  []mux.Pane{pane("s1", mux.StatusIdle, "api")},
				Events: map[string][]events.Event{"s1": {link7}},
				GitHub: gh.Snapshot{PRs: map[string]gh.PR{pr7URL: pr7("CLOSED", "bob", "aaa", nil, false)}},
			},
			want: []summary{{"api", Cleanup, "#7 closed", false}},
		},
		{
			name: "queued PR missing from the snapshot",
			in:   Input{GitHub: gh.Snapshot{Queue: []string{pr9URL}}},
			want: []summary{{"#9", NeedsYou, "review #9 (not started)", false}},
		},
		{
			name: "closed session back in a pane shows only its session row",
			in: Input{
				Panes:  []mux.Pane{pane("s0", mux.StatusIdle, "api")},
				Closed: []closed.Record{{TS: t0, SessionID: "s0", Title: "old work", PRURL: pr7URL}},
				GitHub: gh.Snapshot{PRs: map[string]gh.PR{pr7URL: pr7("OPEN", "bob", "bbb", reviewed, false)}},
			},
			want: []summary{{"#7", NeedsYou, "#7 new commits", false}, {"api", Idle, "", false}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := summarize(Compute(tt.in))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Compute =\n  %+v\nwant\n  %+v", got, tt.want)
			}
		})
	}
}

func TestComputeRowFields(t *testing.T) {
	in := Input{
		Panes: []mux.Pane{pane("s1", mux.StatusUnknown, "api")},
		Events: map[string][]events.Event{"s1": {
			ev("s1", "Stop", 1),
			ev("s1", "UserPromptSubmit", 5),
			ev("s1", "PostToolUse", 9),
			withLink(ev("s1", events.EventLink, 10), "example/app#7"),
		}},
		GitHub: gh.Snapshot{PRs: map[string]gh.PR{pr7URL: pr7("OPEN", "bob", "aaa", nil, false)}},
	}
	rows := Compute(in)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.SessionID != "s1" || r.Pane == nil || r.Pane.PaneID != "p-s1" || r.CWD != "/work/example/app" {
		t.Errorf("identity = %q %+v %q", r.SessionID, r.Pane, r.CWD)
	}
	// Working since the prompt, not since the later PostToolUse.
	if want := t0.Add(5 * time.Second); !r.Since.Equal(want) {
		t.Errorf("Since = %v, want %v", r.Since, want)
	}
	if r.PR == nil || r.PR.URL != pr7URL {
		t.Errorf("PR = %+v, want %s", r.PR, pr7URL)
	}
	if r.Mark != "●" {
		t.Errorf("Mark = %q, want ●", r.Mark)
	}
}

func TestHerdrSinceIsLatestEvent(t *testing.T) {
	in := Input{
		Panes:  []mux.Pane{pane("s1", mux.StatusBlocked, "api")},
		Events: map[string][]events.Event{"s1": {ev("s1", "UserPromptSubmit", 1), ev("s1", "PostToolUse", 4)}},
	}
	if got, want := Compute(in)[0].Since, t0.Add(4*time.Second); !got.Equal(want) {
		t.Errorf("Since = %v, want %v", got, want)
	}
}

func TestIssueLinkIsDisplayOnly(t *testing.T) {
	issue := "https://github.com/example/app/issues/3"
	in := Input{
		Panes:  []mux.Pane{pane("s1", mux.StatusIdle, "api")},
		Events: map[string][]events.Event{"s1": {withLink(ev("s1", events.EventLink, 1), issue)}},
	}
	rows := Compute(in)
	if rows[0].PR != nil || rows[0].Detail != issue {
		t.Errorf("row = %+v, want PR nil and Detail %q", rows[0], issue)
	}
	if got := LinkedPRs(in); len(got) != 0 {
		t.Errorf("LinkedPRs = %v, want none", got)
	}
}

func TestTitlePriority(t *testing.T) {
	long := strings.Repeat("あ", 45)
	title := withText(ev("s1", events.EventTitle, 1), "from title")
	full := transcript.Info{CustomTitle: "custom", AITitle: "ai", LastPrompt: "prompt"}
	tests := []struct {
		name  string
		label string
		evs   []events.Event
		tr    transcript.Info
		want  string
	}{
		{"bopeep title first", "tab", []events.Event{title}, full, "from title"},
		{"custom-title", "tab", nil, full, "custom"},
		{"tab label", "tab", nil, transcript.Info{AITitle: "ai", LastPrompt: "prompt"}, "tab"},
		{"numeric tab label skipped", "12", nil, transcript.Info{AITitle: "ai", LastPrompt: "prompt"}, "ai"},
		{"last-prompt", "12", nil, transcript.Info{LastPrompt: "prompt"}, "prompt"},
		{"last-prompt cut at 40 runes", "", nil, transcript.Info{LastPrompt: long}, strings.Repeat("あ", 40)},
		{"session id fallback", "", nil, transcript.Info{}, "s1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := Input{
				Panes:       []mux.Pane{pane("s1", mux.StatusIdle, tt.label)},
				Events:      map[string][]events.Event{"s1": tt.evs},
				Transcripts: map[string]transcript.Info{"s1": tt.tr},
			}
			if got := Compute(in)[0].Title; got != tt.want {
				t.Errorf("Title = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestOrdering(t *testing.T) {
	// Herdr-derived Since is the session's latest event, so the event TS sets the order.
	at := func(sid string, sec int) []events.Event { return []events.Event{ev(sid, "SessionStart", sec)} }
	in := Input{
		Panes: []mux.Pane{
			pane("n-new", mux.StatusBlocked, "n-new"),
			pane("n-zero", mux.StatusBlocked, "n-zero"),
			pane("n-old", mux.StatusBlocked, "n-old"),
			pane("i-old", mux.StatusIdle, "i-old"),
			pane("i-zero", mux.StatusIdle, "i-zero"),
			pane("i-new", mux.StatusIdle, "i-new"),
			pane("w", mux.StatusWorking, "w"),
		},
		Events: map[string][]events.Event{
			"n-new": at("n-new", 30), "n-old": at("n-old", 10),
			"i-new": at("i-new", 30), "i-old": at("i-old", 10),
		},
	}
	var got []string
	for _, r := range Compute(in) {
		got = append(got, r.Title)
	}
	want := []string{"n-old", "n-new", "n-zero", "w", "i-new", "i-old", "i-zero"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestLinkedPRs(t *testing.T) {
	in := Input{
		Panes: []mux.Pane{
			pane("s1", mux.StatusIdle, "a"),
			pane("s2", mux.StatusIdle, "b"),
			pane("s3", mux.StatusIdle, "c"),
		},
		Events: map[string][]events.Event{
			"s1": {withLink(ev("s1", events.EventLink, 1), "example/app#7")},
			"s3": {withLink(ev("s3", events.EventLink, 1), pr7URL)},
			"s9": {withLink(ev("s9", events.EventLink, 1), "example/app#99")},
		},
		Transcripts: map[string]transcript.Info{"s2": {PRs: []transcript.PRRef{
			{Repo: "example/app", Number: 1, URL: "https://github.com/example/app/pull/1"},
			{Repo: "example/app", Number: 9, URL: pr9URL},
		}}},
	}
	want := []string{pr7URL, pr9URL}
	if got := LinkedPRs(in); !reflect.DeepEqual(got, want) {
		t.Errorf("LinkedPRs = %v, want %v", got, want)
	}
}

func TestColumnString(t *testing.T) {
	want := map[Column]string{
		NeedsYou: "NEEDS YOU", WaitingOnOthers: "WAITING ON OTHERS", Working: "WORKING",
		Idle: "IDLE", Cleanup: "CLEANUP",
	}
	for c, s := range want {
		if got := c.String(); got != s {
			t.Errorf("%d.String() = %q, want %q", c, got, s)
		}
	}
}

func TestPaneWithoutSessionIDUsesPaneEvents(t *testing.T) {
	p := pane("", mux.StatusUnknown, "api")
	p.PaneID = "%3"
	onPane := func(e events.Event, paneID string) events.Event {
		e.Pane = &events.PaneRef{Mux: "tmux", PaneID: paneID}
		return e
	}
	in := Input{
		Panes: []mux.Pane{p},
		Events: map[string][]events.Event{
			// s-old ran in this pane before s-new.
			"s-old": {onPane(ev("s-old", "SessionStart", 1), "%3")},
			"s-new": {
				onPane(ev("s-new", "SessionStart", 5), "%3"),
				withText(ev("s-new", events.EventAsk, 6), "which db?"),
				withLink(ev("s-new", events.EventLink, 7), pr7URL),
			},
			"s-other": {onPane(ev("s-other", "SessionStart", 9), "%4")},
		},
	}
	rows := Compute(in)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want one", summarize(rows))
	}
	r := rows[0]
	if r.SessionID != "s-new" || r.Pane == nil || r.Pane.PaneID != "%3" {
		t.Errorf("row = %q pane %+v, want s-new in %%3", r.SessionID, r.Pane)
	}
	if r.Column != NeedsYou || r.Detail != "ask: which db?" {
		t.Errorf("row = %+v, want the session's ask", summarize(rows))
	}
	if got := LinkedPRs(in); len(got) != 1 || got[0] != pr7URL {
		t.Errorf("LinkedPRs = %v, want [%s]", got, pr7URL)
	}
}

func TestPaneWithoutAnySessionIsShown(t *testing.T) {
	labelled := pane("", mux.StatusWorking, "api")
	labelled.PaneID, labelled.TabID = "pane-0001-abcdef", "t1"
	bare := pane("", mux.StatusBlocked, "2")
	bare.PaneID, bare.TabID = "pane-0002-abcdef", "t2"
	rows := Compute(Input{Panes: []mux.Pane{labelled, bare}})
	want := []summary{
		{"pane-000", NeedsYou, "blocked", false},
		{"api", Working, "working", false},
	}
	if got := summarize(rows); !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %+v, want %+v", got, want)
	}
	for _, r := range rows {
		if r.Pane == nil || r.SessionID != "" {
			t.Errorf("row %q: Pane=%v SessionID=%q", r.Title, r.Pane, r.SessionID)
		}
	}
}

const pr42URL = "https://github.com/example/app/pull/42"

// worktreeInput is one pane, s1, whose session sits in a claude -w worktree
// for #42 of example/app.
func worktreeInput(cwd string) Input {
	p := pane("s1", mux.StatusIdle, "a")
	p.CWD = cwd
	return Input{
		Panes: []mux.Pane{p},
		Repos: map[string]string{"/src/app": "example/app"},
	}
}

func TestWorktreeLinksPR(t *testing.T) {
	in := worktreeInput("/src/app/.claude/worktrees/pr-42/sub")
	if got := LinkedPRs(in); !reflect.DeepEqual(got, []string{pr42URL}) {
		t.Errorf("LinkedPRs = %v, want [%s]", got, pr42URL)
	}
	rows := Compute(in)
	if len(rows) != 1 || rows[0].PR == nil || rows[0].PR.URL != pr42URL {
		t.Errorf("rows = %+v, want one row linked to %s", rows, pr42URL)
	}
}

func TestWorktreeUsesEventCWDWhenPaneHasNone(t *testing.T) {
	in := worktreeInput("")
	e := ev("s1", "SessionStart", 1)
	e.CWD = "/src/app/.claude/worktrees/pr-42"
	in.Events = map[string][]events.Event{"s1": {e}}
	if got := LinkedPRs(in); !reflect.DeepEqual(got, []string{pr42URL}) {
		t.Errorf("LinkedPRs = %v, want [%s]", got, pr42URL)
	}
}

func TestExplicitLinkBeatsWorktree(t *testing.T) {
	in := worktreeInput("/src/app/.claude/worktrees/pr-42")
	in.Events = map[string][]events.Event{"s1": {withLink(ev("s1", events.EventLink, 1), "example/app#7")}}
	if got := LinkedPRs(in); !reflect.DeepEqual(got, []string{pr7URL}) {
		t.Errorf("LinkedPRs = %v, want [%s]", got, pr7URL)
	}
}

func TestTranscriptPRBeatsWorktree(t *testing.T) {
	in := worktreeInput("/src/app/.claude/worktrees/pr-42")
	in.Transcripts = map[string]transcript.Info{"s1": {PRs: []transcript.PRRef{{URL: pr9URL}}}}
	if got := LinkedPRs(in); !reflect.DeepEqual(got, []string{pr9URL}) {
		t.Errorf("LinkedPRs = %v, want [%s]", got, pr9URL)
	}
}

func TestWorktreeWithoutRepoNotLinked(t *testing.T) {
	in := worktreeInput("/src/app/.claude/worktrees/pr-42")
	in.Repos = nil
	if got := LinkedPRs(in); len(got) != 0 {
		t.Errorf("LinkedPRs = %v, want none", got)
	}
}

func TestWorktreeFromForegroundCWD(t *testing.T) {
	// Herdr's cwd is the shell's; Claude runs in the worktree.
	in := worktreeInput("/src/app")
	in.Panes[0].ForegroundCWD = "/src/app/.claude/worktrees/pr-42"
	if got := LinkedPRs(in); !reflect.DeepEqual(got, []string{pr42URL}) {
		t.Errorf("LinkedPRs = %v, want [%s]", got, pr42URL)
	}
}

func TestWorktreeForegroundCWDBeatsShellCWD(t *testing.T) {
	// The shell started in pr-42, but Claude now runs in another worktree.
	in := worktreeInput("/src/app/.claude/worktrees/pr-42")
	in.Panes[0].ForegroundCWD = "/src/app/.claude/worktrees/review"
	if got := LinkedPRs(in); len(got) != 0 {
		t.Errorf("LinkedPRs = %v, want none", got)
	}
}

func TestWorktreeEventCWDBeatsShellCWD(t *testing.T) {
	in := worktreeInput("/src/app")
	e := ev("s1", "SessionStart", 1)
	e.CWD = "/src/app/.claude/worktrees/pr-42"
	in.Events = map[string][]events.Event{"s1": {e}}
	if got := LinkedPRs(in); !reflect.DeepEqual(got, []string{pr42URL}) {
		t.Errorf("LinkedPRs = %v, want [%s]", got, pr42URL)
	}
}

func TestWorktreeLinkClaimsQueuedPRIgnoringCase(t *testing.T) {
	in := worktreeInput("/src/app/.claude/worktrees/pr-42")
	in.Repos = map[string]string{"/src/app": "Example/App"}
	in.GitHub = gh.Snapshot{Queue: []string{pr42URL}}
	rows := Compute(in)
	if len(rows) != 1 || rows[0].Pane == nil {
		t.Errorf("rows = %+v, want only the session row", summarize(rows))
	}
}
