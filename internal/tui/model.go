// Package tui is the board screen of `bopeep tui` (spec §10). All file and
// command I/O runs in tea.Cmds; Update and View only work on loaded data.
package tui

import (
	"fmt"
	"path/filepath"
	"slices"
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
	"github.com/itochan/bopeep/internal/transcript"
)

const noticeFor = 5 * time.Second

// Deps is what the TUI talks to. Mux is nil outside Herdr. Git runs git for
// the worktree cleanup after a close and for finding clones; nil skips both.
// LookPath finds ghq for Enter on a tabless PR row; nil means no ghq. ProjectsDir is Claude
// Code's ~/.claude/projects, where transcripts of sessions without events are
// looked up; empty skips that.
type Deps struct {
	StateDir    string
	ProjectsDir string
	Mux         mux.Mux
	GH          gh.Client
	Now         func() time.Time
	OpenURL     func(url string) error
	Git         execx.Runner
	LookPath    func(file string) (string, error)
}

type model struct {
	d      Deps
	reader *transcript.Reader
	origin *repo.Cache // origins of clones with claude -w worktrees
	now    time.Time
	width  int
	height int

	// Loaded data.
	events      map[string][]events.Event
	transcripts map[string]transcript.Info
	repos       map[string]string
	closed      []closed.Record
	panes       []mux.Pane
	localSeq    int // last local load started
	localGot    int // last local load applied
	panesSeq    int
	panesGot    int
	localLoaded bool
	panesLoaded bool
	liveAsked   map[string]bool // pane session ids given to the last local load
	eventsSig   time.Time
	herdrErr    string

	// GitHub.
	me           string
	viewerFailed bool
	viewerErr    string
	good         gh.Snapshot  // last snapshot fetched without error (or the cache)
	failed       *gh.Snapshot // last fetch, when it had an error
	wantFetch    bool
	fetching     bool

	rows []board.Row

	// Tabs opened with Enter on a tabless PR row, keyed by PR URL. starting
	// holds PRs whose tab is being opened; started the tab opened for a PR
	// until its session shows on a row, so Enter focuses it, not a new one.
	starting map[string]bool
	started  map[string]mux.Pane
	cursor   int               // index among the selectable lines
	folded   map[groupKey]bool // folded repo groups; kept only while running

	// Closing a tab (spec §11).
	closing bool          // a check or close is running
	confirm *confirmClose // asking whether to close despite blockers
	remove  *removeAsk    // asking whether to remove a worktree

	notice      string
	noticeUntil time.Time
}

// confirmClose is a close waiting for the user's go-ahead.
type confirmClose struct {
	row      board.Row
	blockers []closer.Blocker
}

// removeAsk is a worktree removal waiting for the user's go-ahead.
type removeAsk struct {
	path    string
	ignored []string // ignored paths that removal would delete
}

// New returns the board model.
func New(d Deps) tea.Model {
	return model{
		d:         d,
		reader:    transcript.NewReader(),
		origin:    repo.NewCache(d.Git),
		starting:  map[string]bool{},
		started:   map[string]mux.Pane{},
		now:       d.Now(),
		width:     80,
		wantFetch: true,
	}
}

// Run shows the board until the user quits.
func Run(d Deps) error {
	_, err := tea.NewProgram(New(d)).Run()
	return err
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		loadCache(m.d.StateDir),
		loadLocal(m.d.StateDir, m.d.ProjectsDir, nil, nil, m.reader, m.origin, m.localSeq),
		loadViewer(m.d.GH),
		eventsTick(),
		ghTick(),
	}
	if m.d.Mux != nil {
		cmds = append(cmds, loadPanes(m.d.Mux, m.panesSeq), panesTick())
	}
	return tea.Batch(cmds...)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.now = m.d.Now()
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		return m.key(msg)
	case tea.MouseClickMsg:
		m.click(msg.Mouse())
	case tea.MouseWheelMsg:
		m.wheel(msg.Mouse())

	case eventsTickMsg:
		cmd = tea.Batch(statEvents(m.d.StateDir), eventsTick())
	case eventsSigMsg:
		if !msg.sig.Equal(m.eventsSig) {
			m.eventsSig = msg.sig
			cmd = m.reloadLocal()
		}
	case panesTickMsg:
		if m.d.Mux != nil {
			cmd = tea.Batch(m.reloadPanes(), panesTick())
		}
	case ghTickMsg:
		if !m.viewerFailed {
			m.wantFetch = true
		}
		cmd = tea.Batch(m.tryFetch(), ghTick())

	case localMsg:
		if msg.seq < m.localGot {
			break
		}
		m.localGot, m.localLoaded = msg.seq, true
		if msg.err != nil {
			m.setNotice("load: " + msg.err.Error())
		}
		if !msg.failed {
			m.events, m.closed, m.transcripts, m.repos = msg.events, msg.closed, msg.transcripts, msg.repos
		}
		cmd = m.tryFetch()
	case panesMsg:
		if msg.seq < m.panesGot {
			break
		}
		m.panesGot, m.panesLoaded = msg.seq, true
		if msg.err != nil {
			m.herdrErr = msg.err.Error()
		} else {
			m.herdrErr, m.panes = "", msg.panes
		}
		cmd = m.tryFetch()
		if m.newLiveSession() {
			// Its transcript may need looking up (a session without events).
			cmd = tea.Batch(cmd, m.reloadLocal())
		}

	case viewerMsg:
		switch {
		case msg.err != nil:
			m.viewerFailed, m.viewerErr = true, msg.err.Error()
		case msg.login == "":
			m.viewerFailed, m.viewerErr = true, "gh api user returned an empty login"
		default:
			m.viewerFailed, m.viewerErr, m.me = false, "", msg.login
			cmd = m.tryFetch()
		}
		if m.viewerFailed {
			m.wantFetch = false
		}
	case cacheMsg:
		if msg.err != nil {
			m.setNotice("gh cache: " + msg.err.Error())
		} else if msg.snap.FetchedAt.After(m.good.FetchedAt) {
			m.good = msg.snap
		}
	case fetchMsg:
		m.fetching = false
		if msg.snap.Err == "" {
			m.good, m.failed = msg.snap, nil
			cmd = saveCache(m.d.StateDir, msg.snap)
		} else {
			f := msg.snap
			m.failed = &f
		}
		cmd = tea.Batch(cmd, m.tryFetch())
	case savedMsg:
		if msg.err != nil {
			m.setNotice("gh cache: " + msg.err.Error())
		}
	case actionMsg:
		if msg.err != nil {
			m.setNotice(msg.err.Error())
		}
	case startedMsg:
		m.applyStarted(msg)

	case checkMsg:
		switch {
		case msg.err != nil:
			m.closing = false
			m.setNotice("close: " + msg.err.Error())
		case len(msg.blockers) > 0:
			m.closing = false
			m.confirm = &confirmClose{row: msg.row, blockers: msg.blockers}
		default:
			cmd = m.startClose(msg.row)
		}
	case closeMsg:
		m.closing = false
		if msg.err != nil {
			m.setNotice("close: " + msg.err.Error())
			break
		}
		m.setNotice(closedNotice(msg.row.Title))
		cmds := []tea.Cmd{m.reloadLocal()}
		if m.d.Mux != nil {
			cmds = append(cmds, m.reloadPanes())
		}
		if m.d.Git != nil && msg.row.CWD != "" {
			cmds = append(cmds, checkWorktree(m.d.Git, msg.row))
		}
		cmd = tea.Batch(cmds...)
	case worktreeMsg:
		switch {
		case msg.ok && m.worktreeInUse(msg.path, msg.paneID):
			m.setNotice(closedNotice(msg.title) + "; worktree kept: in use by another session")
		case msg.ok:
			m.remove = &removeAsk{path: msg.path, ignored: msg.ignored}
		case msg.reason != closer.ReasonNotGit && msg.reason != closer.ReasonNotLinked:
			// Only a linked worktree is worth a word on why it stays.
			m.setNotice(closedNotice(msg.title) + "; worktree kept: " + msg.reason)
		}
	case removedMsg:
		if msg.err != nil {
			m.setNotice("remove worktree: " + msg.err.Error())
		} else {
			m.setNotice("removed worktree " + msg.path)
		}
	}
	m.recompute()
	return m, cmd
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k == "ctrl+c" {
		return m, tea.Quit
	}
	// A question on screen takes the key: y says yes, anything else no.
	if c := m.confirm; c != nil {
		m.confirm = nil
		if k == "y" {
			return m, m.startClose(c.row)
		}
		m.setNotice("close cancelled")
		return m, nil
	}
	if r := m.remove; r != nil {
		m.remove = nil
		if k == "y" {
			return m, removeWorktree(m.d.Git, r.path)
		}
		m.setNotice("worktree kept: " + r.path)
		return m, nil
	}

	switch k {
	case "q":
		return m, tea.Quit
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "enter":
		if l, ok := m.current(); ok && l.kind == lineGroup {
			m.toggle(l.key())
			return m, nil
		}
		cmd := m.enter()
		return m, cmd
	case "r":
		return m.refresh()
	case "x":
		return m.startCheck()
	}
	return m, nil
}

// move moves the cursor by d selectable lines, stopping at the first and last.
func (m *model) move(d int) {
	m.cursor = max(min(m.cursor+d, len(m.selectables())-1), 0)
}

// asking reports whether a yes/no question is on screen.
func (m model) asking() bool { return m.confirm != nil || m.remove != nil }

// click selects the line under a left click. A click on a column header, the
// footer or a question selects nothing.
func (m *model) click(ms tea.Mouse) {
	if ms.Button != tea.MouseLeft || m.asking() {
		return
	}
	ls := m.lines()
	top, n := m.visible(ls, len(m.foot()))
	if ms.Y < 0 || ms.Y >= n || !ls[top+ms.Y].selectable() {
		return
	}
	m.cursor = 0
	for _, l := range ls[:top+ms.Y] {
		if l.selectable() {
			m.cursor++
		}
	}
}

// wheel moves the cursor a line per wheel step, as the terminal did with the
// arrow keys before the board took the mouse.
func (m *model) wheel(ms tea.Mouse) {
	if m.asking() {
		return
	}
	switch ms.Button {
	case tea.MouseWheelUp:
		m.move(-1)
	case tea.MouseWheelDown:
		m.move(1)
	}
}

// startCheck begins closing the selected row's tab by looking for work that
// closing would lose. Rows without a tab have nothing to close.
func (m model) startCheck() (tea.Model, tea.Cmd) {
	if len(m.rows) == 0 || m.d.Mux == nil || m.closing {
		return m, nil
	}
	r := m.selected()
	if r.Pane == nil {
		return m, nil
	}
	m.closing = true
	return m, checkClose(m.d.Mux, r, slices.Clone(m.rows))
}

func (m *model) startClose(row board.Row) tea.Cmd {
	m.closing = true
	return closeTab(m.d.Mux, m.d.StateDir, row, m.now)
}

// worktreeInUse reports whether a pane other than closedPane works in path or
// below it.
func (m model) worktreeInUse(path, closedPane string) bool {
	path = filepath.Clean(path)
	for _, p := range m.panes {
		if p.PaneID == closedPane || p.CWD == "" {
			continue
		}
		cwd := filepath.Clean(p.CWD)
		if cwd == path || strings.HasPrefix(cwd, path+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func closedNotice(title string) string {
	return fmt.Sprintf("closed %q", clean(title))
}

// toggle folds or unfolds a repo group. The cursor stays on its header, which
// keeps its place among the selectable lines since only lines after it change.
func (m *model) toggle(k groupKey) {
	if m.folded == nil {
		m.folded = map[groupKey]bool{}
	}
	m.folded[k] = !m.folded[k]
}

func (m *model) enter() tea.Cmd {
	r := m.selected()
	switch {
	case r.Pane != nil && m.d.Mux != nil:
		return focusPane(m.d.Mux, *r.Pane)
	case r.PR != nil && r.PR.URL != "" && m.d.Mux != nil:
		return m.startPR(*r.PR)
	case r.PR != nil && r.PR.URL != "" && m.d.OpenURL != nil:
		return openURL(m.d.OpenURL, r.PR.URL)
	}
	return nil
}

// startPR opens a tab for a PR without one: it focuses the tab opened for it
// earlier, if that still exists, and otherwise opens a new one running
// `claude -w '#N'`. A PR whose tab is still being opened is left alone.
func (m *model) startPR(pr gh.PR) tea.Cmd {
	if m.starting[pr.URL] {
		m.setNotice(fmt.Sprintf("starting #%d…", pr.Number))
		return nil
	}
	m.starting[pr.URL] = true
	prev, ok := m.started[pr.URL]
	var focusFirst *mux.Pane
	if ok {
		focusFirst = &prev
	}
	return startTab(m.d, slices.Clone(m.panes), pr, focusFirst)
}

// forgetLinkedStarts forgets the tabs opened for PRs that now show on a row with
// a tab: their session has linked.
func (m *model) forgetLinkedStarts() {
	for _, r := range m.rows {
		if r.Pane == nil || r.PR == nil {
			continue
		}
		for u := range m.started {
			if strings.EqualFold(u, r.PR.URL) {
				delete(m.started, u)
			}
		}
	}
}

// refresh reloads everything now. A failed viewer lookup is retried, since the
// user may have just logged in to gh.
func (m model) refresh() (tea.Model, tea.Cmd) {
	cmds := []tea.Cmd{m.reloadLocal()}
	if m.d.Mux != nil {
		cmds = append(cmds, m.reloadPanes())
	}
	m.wantFetch = true
	if m.viewerFailed {
		cmds = append(cmds, loadViewer(m.d.GH))
	} else {
		cmds = append(cmds, m.tryFetch())
	}
	return m, tea.Batch(cmds...)
}

func (m *model) reloadLocal() tea.Cmd {
	m.localSeq++
	live := m.liveSessions()
	m.liveAsked = make(map[string]bool, len(live))
	for _, id := range live {
		m.liveAsked[id] = true
	}
	return loadLocal(m.d.StateDir, m.d.ProjectsDir, live, m.paneCWDs(), m.reader, m.origin, m.localSeq)
}

// liveSessions lists the session ids the panes report.
func (m model) liveSessions() []string {
	var out []string
	for _, p := range m.panes {
		if p.SessionID != "" {
			out = append(out, p.SessionID)
		}
	}
	return out
}

// paneCWDs lists the panes' working directories, the shell's and the
// foreground process's.
func (m model) paneCWDs() []string {
	var out []string
	for _, p := range m.panes {
		for _, d := range []string{p.CWD, p.ForegroundCWD} {
			if d != "" {
				out = append(out, d)
			}
		}
	}
	return out
}

// newLiveSession reports whether a pane runs a session the last local load
// was not told about.
func (m model) newLiveSession() bool {
	for _, id := range m.liveSessions() {
		if !m.liveAsked[id] {
			return true
		}
	}
	return false
}

func (m *model) reloadPanes() tea.Cmd {
	m.panesSeq++
	return loadPanes(m.d.Mux, m.panesSeq)
}

// tryFetch starts a GitHub fetch when one is wanted, none is running, the
// viewer is known and sessions are loaded (so linked PRs are included).
func (m *model) tryFetch() tea.Cmd {
	if !m.wantFetch || m.fetching || m.me == "" || !m.localLoaded || (m.d.Mux != nil && !m.panesLoaded) {
		return nil
	}
	m.wantFetch, m.fetching = false, true
	return fetchGitHub(m.d.GH, m.me, board.LinkedPRs(m.input()))
}

// snapshot is the GitHub state to show: the last good snapshot, overlaid with
// a failed fetch's partial results.
func (m model) snapshot() gh.Snapshot {
	if m.failed != nil {
		return mergeSnapshots(m.good, *m.failed)
	}
	return m.good
}

func (m model) input() board.Input {
	return board.Input{
		Now: m.now, Events: m.events, Panes: m.panes,
		Transcripts: m.transcripts, GitHub: m.snapshot(), Closed: m.closed,
		Repos: m.repos,
	}
}

// recompute rebuilds the rows, keeping the selection on the same line when it
// is still there. A selected row now hidden in a folded group hands the
// selection to that group's header.
func (m *model) recompute() {
	var key, rkey string
	if l, ok := m.current(); ok {
		key = m.lineKey(l)
		if l.kind == lineRow {
			rkey = rowKey(m.rows[l.row])
		}
	}
	m.rows = board.Compute(m.input())
	m.forgetLinkedStarts()
	sel := m.selectables()
	if key != "" && m.find(sel, key) {
		return
	}
	if rkey != "" {
		for _, r := range m.rows {
			if rowKey(r) == rkey {
				g := line{kind: lineGroup, column: r.Column, repo: groupRepo(r)}
				if g.repo != "" && m.find(sel, m.lineKey(g)) {
					return
				}
				break
			}
		}
	}
	if m.cursor >= len(sel) {
		m.cursor = max(len(sel)-1, 0)
	}
}

// find moves the cursor to the selectable line with key, reporting whether
// there is one.
func (m *model) find(sel []line, key string) bool {
	for i, l := range sel {
		if m.lineKey(l) == key {
			m.cursor = i
			return true
		}
	}
	return false
}

// lines lays out the rows for display. It is derived on each call so that it
// never goes stale against rows or folded.
func (m model) lines() []line { return buildLines(m.rows, m.folded) }

// selectables are the lines the cursor can rest on, in display order.
func (m model) selectables() []line {
	var out []line
	for _, l := range m.lines() {
		if l.selectable() {
			out = append(out, l)
		}
	}
	return out
}

// current is the selected line; false when there is none.
func (m model) current() (line, bool) {
	sel := m.selectables()
	if m.cursor < len(sel) {
		return sel[m.cursor], true
	}
	return line{}, false
}

// lineKey identifies a selectable line across recomputes.
func (m model) lineKey(l line) string {
	if l.kind == lineRow {
		return "row\x00" + rowKey(m.rows[l.row])
	}
	return fmt.Sprintf("group\x00%d\x00%s", l.column, l.repo)
}

// rowKey identifies a row across recomputes. The pane id tells apart panes
// without a known session.
func rowKey(r board.Row) string {
	u, p := "", ""
	if r.PR != nil {
		u = r.PR.URL
	}
	if r.Pane != nil {
		p = r.Pane.PaneID
	}
	return fmt.Sprintf("%s\x00%s\x00%s", r.SessionID, u, p)
}

// selected is the selected row; the zero Row when a repo header or nothing is
// selected.
func (m model) selected() board.Row {
	if l, ok := m.current(); ok && l.kind == lineRow {
		return m.rows[l.row]
	}
	return board.Row{}
}

func (m *model) setNotice(s string) {
	m.notice, m.noticeUntil = s, m.now.Add(noticeFor)
}

func (m *model) applyStarted(msg startedMsg) {
	delete(m.starting, msg.url)
	switch {
	case msg.noClone:
		text := "no local clone of " + msg.repo + "; opened in browser"
		if msg.err != nil {
			text = "no local clone of " + msg.repo + "; " + msg.err.Error()
		}
		m.setNotice(text)
		return
	case msg.pane.PaneID != "":
		m.started[msg.url] = msg.pane
	default:
		delete(m.started, msg.url)
	}
	if msg.err != nil {
		m.setNotice("start: " + msg.err.Error())
	}
}
