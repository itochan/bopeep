// Package board merges events, panes, transcripts, GitHub and closed sessions
// into the rows of the board (spec §8). It does no I/O.
package board

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/itochan/bopeep/internal/closed"
	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/gh"
	"github.com/itochan/bopeep/internal/mux"
	"github.com/itochan/bopeep/internal/repo"
	"github.com/itochan/bopeep/internal/transcript"
)

// Column is a board column, declared in display order.
type Column int

// Columns.
const (
	NeedsYou Column = iota
	WaitingOnOthers
	Working
	Idle
	Cleanup
)

func (c Column) String() string {
	switch c {
	case NeedsYou:
		return "NEEDS YOU"
	case WaitingOnOthers:
		return "WAITING ON OTHERS"
	case Working:
		return "WORKING"
	case Idle:
		return "IDLE"
	case Cleanup:
		return "CLEANUP"
	}
	return fmt.Sprintf("Column(%d)", int(c))
}

// Row is one line of the board.
type Row struct {
	Column    Column
	SessionID string         // empty for tabless PR rows
	Pane      *mux.Pane      // set only for rows with a tab
	Closed    *closed.Record // set only for closed-session rows
	Title     string
	Detail    string
	Since     time.Time // zero when unknown
	// PR is the row's pull request. When it is linked but missing from the
	// GitHub snapshot, only URL, Repo and Number are filled.
	PR   *gh.PR
	CWD  string
	Mark string
}

// Input is everything the board is computed from.
type Input struct {
	Now time.Time
	// Events are keyed by session id, each sorted by TS ascending.
	Events      map[string][]events.Event
	Panes       []mux.Pane
	Transcripts map[string]transcript.Info
	GitHub      gh.Snapshot
	Closed      []closed.Record
	// Repos maps a clone's path to the owner/repo of its origin, for linking
	// sessions in `claude -w '#N'` worktrees (see repo.WorktreePR).
	Repos map[string]string
}

type session struct {
	id    string // empty when neither the pane nor any event names one
	pane  mux.Pane
	evs   []events.Event
	prURL string
	issue string
}

// sessions returns the sessions to show: those running in a pane, once each.
// A pane that does not report its session id (tmux never does) gets the
// session of the newest event recorded in that pane, like
// report.ResolveSession; a pane with neither is still shown, without a
// session.
func sessions(in Input) []session {
	seen := map[string]bool{}
	var out []session
	for _, p := range in.Panes {
		id := p.SessionID
		if id == "" {
			id = sessionInPane(in.Events, p.PaneID)
		}
		if id != "" {
			if seen[id] {
				continue
			}
			seen[id] = true
		}
		evs := in.Events[id]
		pr, issue := linkOf(evs, in.Transcripts[id], worktreeLink(in.Repos, p, evs))
		out = append(out, session{id: id, pane: p, evs: evs, prURL: pr, issue: issue})
	}
	return out
}

// worktreeLink returns the PR a session's Claude Code worktree was created
// for, or "". Claude's own directory is wanted, not the shell's: the pane's
// foreground CWD, else the newest event CWD (reported by Claude's hooks), else
// the pane's CWD.
func worktreeLink(repos map[string]string, p mux.Pane, evs []events.Event) string {
	cwd := p.ForegroundCWD
	for i := len(evs) - 1; cwd == "" && i >= 0; i-- {
		cwd = evs[i].CWD
	}
	if cwd == "" {
		cwd = p.CWD
	}
	clone, n, ok := repo.WorktreePR(cwd)
	if !ok || repos[clone] == "" {
		return ""
	}
	return pullURL(repos[clone], n)
}

// sessionInPane returns the session of the newest event recorded in paneID,
// or "".
func sessionInPane(all map[string][]events.Event, paneID string) string {
	if paneID == "" {
		return ""
	}
	var best events.Event
	found := false
	for _, evs := range all {
		for _, ev := range evs {
			if ev.Pane == nil || ev.Pane.PaneID != paneID {
				continue
			}
			if !found || ev.TS.After(best.TS) || (ev.TS.Equal(best.TS) && ev.SessionID > best.SessionID) {
				best, found = ev, true
			}
		}
	}
	return best.SessionID
}

// LinkedPRs returns the PR URLs linked to the shown sessions, deduplicated and
// sorted, for gh.Fetch.
func LinkedPRs(in Input) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range sessions(in) {
		if s.prURL != "" && !seen[s.prURL] {
			seen[s.prURL] = true
			out = append(out, s.prURL)
		}
	}
	sort.Strings(out)
	return out
}

// Compute returns the board rows in column order, each column sorted: NEEDS YOU
// by Since oldest first, the others newest first, unknown Since last.
func Compute(in Input) []Row {
	var rows []Row
	claimed := urlSet{}        // PR URLs already shown on a row
	shown := map[string]bool{} // session ids with a row

	for _, s := range sessions(in) {
		rows = append(rows, sessionRow(in, s))
		if s.id != "" {
			shown[s.id] = true
		}
		if s.prURL != "" {
			claimed.add(s.prURL)
		}
	}

	queued := map[string]bool{}
	for _, u := range in.GitHub.Queue {
		queued[u] = true
	}

	rows = append(rows, closedRows(in, shown, claimed, queued)...)
	rows = append(rows, tablessRows(in, claimed, queued)...)
	sortRows(rows)
	return rows
}

func sessionRow(in Input, s session) Row {
	p := s.pane
	state, since := agentStateOf(p, s.evs)
	f := facts{
		state: state,
		ask:   activeReport(s.evs, events.EventAsk),
		wait:  activeReport(s.evs, events.EventWait),
		pr:    lookupPR(in.GitHub, s.prURL),
	}
	col, detail, mark := decide(f)
	if detail == "" {
		detail = s.issue
	}
	cwd := p.CWD
	for i := len(s.evs) - 1; cwd == "" && i >= 0; i-- {
		cwd = s.evs[i].CWD
	}
	return Row{
		Column: col, SessionID: s.id, Pane: &p,
		Title:  sessionTitle(s.id, p, s.evs, in.Transcripts[s.id]),
		Detail: detail, Since: since, PR: f.pr, CWD: cwd, Mark: mark,
	}
}

// closedRows shows closed sessions whose PR got new commits or a re-request,
// unless the session is back in a pane or the PR is already on a row. When
// several records share a PR, the latest wins.
func closedRows(in Input, shown map[string]bool, claimed urlSet, queued map[string]bool) []Row {
	latest := map[string]closed.Record{}
	for _, r := range in.Closed {
		u, _ := normalizeLink(r.PRURL)
		if u == "" || claimed.has(u) || shown[r.SessionID] {
			continue
		}
		pr, ok := in.GitHub.PRs[u]
		if !ok {
			continue
		}
		if sig := gh.Classify(pr); sig != gh.SignalNewCommits && sig != gh.SignalReRequested {
			continue
		}
		if prev, ok := latest[u]; !ok || !r.TS.Before(prev.TS) {
			latest[u] = r
		}
	}
	var rows []Row
	for u, r := range latest {
		claimed.add(u)
		f := facts{pr: lookupPR(in.GitHub, u), queued: queued[u]}
		col, detail, mark := decide(f)
		title := r.Title
		if title == "" {
			title = shortID(r.SessionID)
		}
		rows = append(rows, Row{
			Column: col, SessionID: r.SessionID, Closed: &r,
			Title: title, Detail: detail, PR: f.pr, CWD: r.CWD, Mark: mark,
		})
	}
	return rows
}

// tablessRows shows PRs not linked to any row: the review queue, and reviewed
// PRs with new commits, a re-request or waiting on the author.
func tablessRows(in Input, claimed urlSet, queued map[string]bool) []Row {
	urls := append([]string(nil), in.GitHub.Queue...)
	for u, pr := range in.GitHub.PRs {
		switch gh.Classify(pr) {
		case gh.SignalNewCommits, gh.SignalReRequested, gh.SignalWaitingAuthor:
			urls = append(urls, u)
		}
	}
	var rows []Row
	for _, u := range urls {
		if claimed.has(u) {
			continue
		}
		claimed.add(u)
		f := facts{pr: lookupPR(in.GitHub, u), queued: queued[u]}
		col, detail, mark := decide(f)
		rows = append(rows, Row{Column: col, Title: reviewTitle(f.pr, u), Detail: detail, PR: f.pr, Mark: mark})
	}
	return rows
}

// reviewTitle names a tabless PR row "#N <PR title>", "#N" while the title is
// unknown, or by its URL while the number is.
func reviewTitle(pr *gh.PR, url string) string {
	if pr == nil || pr.Number <= 0 {
		return url
	}
	if t := strings.TrimSpace(pr.Title); t != "" {
		return fmt.Sprintf("#%d %s", pr.Number, t)
	}
	return fmt.Sprintf("#%d", pr.Number)
}

// lookupPR returns the snapshot's PR for url, a stub with only the URL parts
// when the snapshot lacks it, or nil when url is empty.
func lookupPR(snap gh.Snapshot, url string) *gh.PR {
	if url == "" {
		return nil
	}
	if pr, ok := snap.PRs[url]; ok {
		if pr.URL == "" {
			pr.URL = url
		}
		return &pr
	}
	return &gh.PR{URL: url, Repo: prRepo(url), Number: prNumber(url)}
}

func sortRows(rows []Row) {
	key := func(r Row) string {
		u, p := "", ""
		if r.PR != nil {
			u = r.PR.URL
		}
		if r.Pane != nil {
			p = r.Pane.PaneID
		}
		return r.SessionID + "\x00" + u + "\x00" + p
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		if az, bz := a.Since.IsZero(), b.Since.IsZero(); az != bz {
			return bz
		}
		if !a.Since.Equal(b.Since) {
			if a.Column == NeedsYou {
				return a.Since.Before(b.Since)
			}
			return a.Since.After(b.Since)
		}
		return key(a) < key(b)
	})
}

// urlSet is a set of PR URLs compared ignoring case: GitHub owner and repo
// names are case-insensitive, and a URL built from a clone's origin may be
// spelled differently from the one GitHub returns.
type urlSet map[string]bool

func (s urlSet) add(u string)      { s[strings.ToLower(u)] = true }
func (s urlSet) has(u string) bool { return s[strings.ToLower(u)] }
