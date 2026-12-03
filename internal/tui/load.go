package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/itochan/bopeep/internal/board"
	"github.com/itochan/bopeep/internal/closed"
	"github.com/itochan/bopeep/internal/closer"
	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/execx"
	"github.com/itochan/bopeep/internal/gh"
	"github.com/itochan/bopeep/internal/mux"
	"github.com/itochan/bopeep/internal/repo"
	"github.com/itochan/bopeep/internal/start"
	"github.com/itochan/bopeep/internal/transcript"
)

// Refresh intervals (spec §10, task brief).
const (
	eventsInterval = time.Second
	panesInterval  = 3 * time.Second
	ghInterval     = 5 * time.Minute
	muxTimeout     = 10 * time.Second
	gitTimeout     = 30 * time.Second
	originTimeout  = 5 * time.Second
)

// Messages produced by the commands below. seq lets Update drop a result that
// lands after a newer one.
type (
	localMsg struct {
		seq         int
		events      map[string][]events.Event
		closed      []closed.Record
		transcripts map[string]transcript.Info
		repos       map[string]string // clone → owner/repo, for claude -w worktrees
		// err is shown to the user. failed means nothing was loaded and the
		// previous data should stay; a transcript error alone is not fatal.
		err    error
		failed bool
	}
	panesMsg struct {
		seq   int
		panes []mux.Pane
		err   error
	}
	eventsSigMsg struct{ sig time.Time }
	viewerMsg    struct {
		login string
		err   error
	}
	cacheMsg struct {
		snap gh.Snapshot
		err  error
	}
	fetchMsg  struct{ snap gh.Snapshot }
	savedMsg  struct{ err error }
	actionMsg struct{ err error }

	// The close flow (spec §11).
	checkMsg struct {
		row      board.Row
		blockers []closer.Blocker
		err      error
	}
	closeMsg struct {
		row board.Row
		err error
	}
	worktreeMsg struct {
		title   string // of the closed session
		paneID  string // of the closed session, empty without a pane
		path    string
		ok      bool
		reason  string
		ignored []string // ignored paths that removal would delete
	}
	removedMsg struct {
		path string
		err  error
	}

	eventsTickMsg struct{}
	panesTickMsg  struct{}
	ghTickMsg     struct{}
)

func eventsTick() tea.Cmd {
	return tea.Tick(eventsInterval, func(time.Time) tea.Msg { return eventsTickMsg{} })
}

func panesTick() tea.Cmd {
	return tea.Tick(panesInterval, func(time.Time) tea.Msg { return panesTickMsg{} })
}

func ghTick() tea.Cmd {
	return tea.Tick(ghInterval, func(time.Time) tea.Msg { return ghTickMsg{} })
}

// eventsSignature is the latest modification time of the events directory and
// the files in it. Hooks append to existing files, which leaves the directory's
// own mtime unchanged, so the files are stat'ed too. Errors yield what could be
// seen; a missing directory yields the zero time.
func eventsSignature(stateDir string) time.Time {
	dir := filepath.Join(stateDir, "events")
	var latest time.Time
	st, err := os.Stat(dir)
	if err != nil {
		return latest
	}
	latest = st.ModTime()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return latest
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}

func statEvents(stateDir string) tea.Cmd {
	return func() tea.Msg { return eventsSigMsg{sig: eventsSignature(stateDir)} }
}

// loadLocal reads events, closed sessions and, for each session, the
// transcript named by its latest event with a TranscriptPath. A session in
// live (running in a pane) without such an event is looked up as
// <projectsDir>/*/<id>.jsonl, where Claude Code keeps transcripts; an empty
// projectsDir skips that. It also resolves, through repos, the origin of each
// clone that has a `claude -w '#N'` worktree among the event and pane CWDs
// (cwds).
func loadLocal(stateDir, projectsDir string, live, cwds []string, reader *transcript.Reader, repos *repo.Cache, seq int) tea.Cmd {
	return func() tea.Msg {
		evs, err := events.LoadAll(stateDir)
		if err != nil {
			return localMsg{seq: seq, err: err, failed: true}
		}
		recs, err := closed.LoadAll(stateDir)
		if err != nil {
			return localMsg{seq: seq, err: err, failed: true}
		}
		msg := localMsg{seq: seq, events: evs, closed: recs}
		paths := map[string]string{}
		for sid, list := range evs {
			for i := len(list) - 1; i >= 0 && paths[sid] == ""; i-- {
				paths[sid] = list[i].TranscriptPath
			}
		}
		for _, sid := range live {
			if paths[sid] == "" {
				paths[sid] = findTranscript(projectsDir, sid)
			}
		}
		msg.transcripts = map[string]transcript.Info{}
		for sid, path := range paths {
			if path == "" {
				continue
			}
			info, err := reader.Read(path)
			if err != nil {
				msg.err = err
				continue
			}
			msg.transcripts[sid] = info
		}
		msg.repos = worktreeRepos(evs, cwds, repos)
		return msg
	}
}

// worktreeRepos maps each clone with a PR worktree among the CWDs of evs and
// cwds to its origin's owner/repo. Clones without a GitHub origin are left out.
func worktreeRepos(evs map[string][]events.Event, cwds []string, repos *repo.Cache) map[string]string {
	clones := map[string]bool{}
	add := func(cwd string) {
		if clone, _, ok := repo.WorktreePR(cwd); ok {
			clones[clone] = true
		}
	}
	for _, list := range evs {
		for _, ev := range list {
			add(ev.CWD)
		}
	}
	for _, cwd := range cwds {
		add(cwd)
	}
	out := map[string]string{}
	for clone := range clones {
		ctx, cancel := context.WithTimeout(context.Background(), originTimeout)
		if r := repos.Origin(ctx, clone); r != "" {
			out[clone] = r
		}
		cancel()
	}
	return out
}

// findTranscript returns the first <projectsDir>/*/<sid>.jsonl, or "".
func findTranscript(projectsDir, sid string) string {
	if projectsDir == "" || sid == "" || strings.ContainsAny(sid, `*?[]\/`) {
		return ""
	}
	matches, err := filepath.Glob(filepath.Join(projectsDir, "*", sid+".jsonl"))
	if err != nil || len(matches) == 0 {
		return ""
	}
	return matches[0]
}

func loadPanes(m mux.Mux, seq int) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), muxTimeout)
		defer cancel()
		panes, err := m.Panes(ctx)
		return panesMsg{seq: seq, panes: panes, err: err}
	}
}

func loadViewer(c gh.Client) tea.Cmd {
	return func() tea.Msg {
		login, err := c.Viewer(context.Background())
		return viewerMsg{login: login, err: err}
	}
}

func loadCache(stateDir string) tea.Cmd {
	return func() tea.Msg {
		s, err := gh.LoadCache(stateDir)
		return cacheMsg{snap: s, err: err}
	}
}

func fetchGitHub(c gh.Client, me string, linked []string) tea.Cmd {
	return func() tea.Msg {
		return fetchMsg{snap: gh.Fetch(context.Background(), c, me, linked)}
	}
}

func saveCache(stateDir string, s gh.Snapshot) tea.Cmd {
	return func() tea.Msg { return savedMsg{err: gh.SaveCache(stateDir, s)} }
}

func focusPane(m mux.Mux, p mux.Pane) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), muxTimeout)
		defer cancel()
		return actionMsg{err: m.Focus(ctx, p)}
	}
}

// startedMsg is the result of startTab. pane is the tab opened or focused for
// url, empty when there is none; noClone means no local clone of repo was
// found and the PR was opened in the browser instead (err is that failure).
type startedMsg struct {
	url     string
	repo    string
	pane    mux.Pane
	noClone bool
	err     error
}

// startTab focuses prev when given and it still exists; otherwise it locates
// a clone of the PR's repository and opens a tab there running
// `claude -w '#N'`, or opens the PR in the browser when there is no clone.
func startTab(d Deps, panes []mux.Pane, pr gh.PR, prev *mux.Pane) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), muxTimeout)
		defer cancel()
		msg := startedMsg{url: pr.URL, repo: pr.Repo}
		if prev != nil && d.Mux.Focus(ctx, *prev) == nil {
			msg.pane = *prev
			return msg
		}
		lookPath := d.LookPath
		if lookPath == nil {
			lookPath = func(string) (string, error) { return "", start.ErrNoClone }
		}
		run := d.Git
		if run == nil {
			run = func(context.Context, string, ...string) ([]byte, error) { return nil, start.ErrNoClone }
		}
		t, err := start.Locate(ctx, run, lookPath, panes, pr.Repo)
		switch {
		case errors.Is(err, start.ErrNoClone):
			msg.noClone = true
			if d.OpenURL != nil {
				msg.err = d.OpenURL(pr.URL)
			}
			return msg
		case err != nil:
			msg.err = err
			return msg
		}
		msg.pane, msg.err = d.Mux.Open(ctx, start.Spec(t, pr.Repo, pr.Number))
		return msg
	}
}

func openURL(open func(string) error, url string) tea.Cmd {
	return func() tea.Msg { return actionMsg{err: open(url)} }
}

func checkClose(m mux.Mux, row board.Row, rows []board.Row) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), muxTimeout)
		defer cancel()
		bs, err := closer.Check(ctx, m, row, rows)
		return checkMsg{row: row, blockers: bs, err: err}
	}
}

func closeTab(m mux.Mux, stateDir string, row board.Row, now time.Time) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), muxTimeout)
		defer cancel()
		return closeMsg{row: row, err: closer.Close(ctx, m, stateDir, row, now)}
	}
}

// checkWorktree asks whether the closed row's worktree can be removed.
func checkWorktree(run execx.Runner, row board.Row) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		defer cancel()
		msg := worktreeMsg{title: row.Title, path: row.CWD}
		if row.Pane != nil {
			msg.paneID = row.Pane.PaneID
		}
		msg.ok, msg.reason = closer.WorktreeRemovable(ctx, run, row.CWD, row.PR)
		if !msg.ok {
			return msg
		}
		ignored, err := closer.IgnoredFiles(ctx, run, row.CWD)
		if err != nil {
			// Without the list the prompt could not warn about them.
			msg.ok, msg.reason = false, closer.ReasonStatusFailed
			return msg
		}
		msg.ignored = ignored
		return msg
	}
}

func removeWorktree(run execx.Runner, path string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		defer cancel()
		return removedMsg{path: path, err: closer.RemoveWorktree(ctx, run, path)}
	}
}

// mergeSnapshots overlays a failed fetch's partial results on the last good
// snapshot. FetchedAt stays the good one's so the footer shows the cache age.
func mergeSnapshots(good, failed gh.Snapshot) gh.Snapshot {
	out := gh.Snapshot{FetchedAt: good.FetchedAt, Queue: good.Queue, Err: failed.Err, PRErrs: failed.PRErrs}
	out.PRs = make(map[string]gh.PR, len(good.PRs)+len(failed.PRs))
	for u, pr := range good.PRs {
		out.PRs[u] = pr
	}
	for u, pr := range failed.PRs {
		out.PRs[u] = pr
	}
	if len(failed.Queue) > 0 {
		out.Queue = failed.Queue
	}
	return out
}
