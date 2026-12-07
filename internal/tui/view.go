package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/itochan/bopeep/internal/board"
	"github.com/itochan/bopeep/internal/shell"
)

const (
	minTitleWidth = 24 // display cells; CJK characters take 2
	ageWidth      = 4  // "now", "59m", "23h", "99d"
	errWidth      = 60 // runes of gh's error shown in the footer
	keyHelp       = "Enter focus  x close  r refresh  q quit"
	mouseHelp     = "click select  wheel move"
	groupIndent   = 2 // extra cells before a row inside a repo group
)

var (
	headerStyle   = lipgloss.NewStyle().Bold(true)
	selectedStyle = lipgloss.NewStyle().Reverse(true)
	faintStyle    = lipgloss.NewStyle().Faint(true)
)

func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m model) render() string {
	if q := m.question(); q != nil {
		for i, l := range q {
			q[i] = truncate(l, m.width)
		}
		return strings.Join(q, "\n")
	}

	ls := m.lines()
	var body []string
	tw := m.titleWidth()
	n := 0 // index among the selectable lines
	for _, l := range ls {
		if !l.selectable() {
			body = append(body, headerStyle.Render(truncate(fmt.Sprintf("%s (%d)", l.column, l.count), m.width)))
			continue
		}
		body = append(body, m.lineText(l, tw, n == m.cursor))
		n++
	}

	foot := m.foot()
	top, shown := m.visible(ls, len(foot))
	return strings.Join(append(body[top:top+shown], foot...), "\n")
}

// foot is what goes under the body: the selected row's detail lines, then
// the footer.
func (m model) foot() []string {
	var out []string
	if l, ok := m.current(); ok && l.kind == lineRow {
		r := m.rows[l.row]
		prErr := ""
		if r.PR != nil {
			prErr = m.snapshot().PRErrs[r.PR.URL]
		}
		for _, l := range detailLines(r, prErr) {
			out = append(out, faintStyle.Render(truncate(stripControls(l), m.width)))
		}
	}
	return append(out, m.footer()...)
}

// visible is the part of ls the body shows above footLen lines of foot: the
// index of its first line and how many lines follow, with the selected line
// among them. Everything shows while the terminal height is unknown.
func (m model) visible(ls []line, footLen int) (top, n int) {
	room := max(m.height-footLen, 1)
	if m.height <= 0 || len(ls) <= room {
		return 0, len(ls)
	}
	if sel := m.cursorLine(ls); sel >= room {
		top = sel - room + 1
	}
	return top, room
}

// cursorLine is the index in ls of the selected line; -1 when there is none.
func (m model) cursorLine(ls []line) int {
	n := 0
	for i, l := range ls {
		if !l.selectable() {
			continue
		}
		if n == m.cursor {
			return i
		}
		n++
	}
	return -1
}

// question is the screen of a pending yes/no question, or nil when there is
// none.
func (m model) question() []string {
	switch {
	case m.confirm != nil:
		out := []string{fmt.Sprintf("Close tab %q?", clean(m.confirm.row.Title)), ""}
		for _, b := range m.confirm.blockers {
			out = append(out, "  - "+b.Reason)
		}
		return append(out, "", "y close  any other key cancel")
	case m.remove != nil:
		return removePrompt(*m.remove)
	}
	return nil
}

// removePrompt asks to remove a worktree, warning about the ignored entries
// that `git worktree remove` would delete with it. Each part has its own line
// so that cutting a long path never hides the warning or the keys.
func removePrompt(r removeAsk) []string {
	out := []string{"Remove worktree?", clean(r.path)}
	if n := len(r.ignored); n > 0 {
		noun := "entries"
		if n == 1 {
			noun = "entry"
		}
		out = append(out, fmt.Sprintf("%d ignored %s (e.g. %s) will be deleted.", n, noun, clean(r.ignored[0])))
	}
	return append(out, "", "y remove  any other key keep")
}

// rowPad is the cells of a row other than its title and detail: the indent and
// mark ("  ? "), the gap after the title, the age and the space before it.
const rowPad = 4 + 2 + ageWidth + 1

// titleWidth is the width of the title column: as wide as the longest title,
// but at least minTitleWidth and at most half of what the terminal leaves for
// title and detail, so that a wide terminal shows whole titles and the detail
// keeps its room. It is the same for every row, scrolled out of view or not,
// so the columns line up and stay put while scrolling.
func (m model) titleWidth() int {
	longest := 0
	for _, r := range m.rows {
		w := lipgloss.Width(clean(r.Title))
		if groupRepo(r) != "" {
			w += groupIndent
		}
		longest = max(longest, w)
	}
	return max(min(longest, (m.width-rowPad)/2), minTitleWidth)
}

// lineText renders a repo header or a row; a row inside a group is indented
// by groupIndent.
func (m model) lineText(l line, tw int, selected bool) string {
	if l.kind == lineGroup {
		arrow := "▾"
		if l.folded {
			arrow = "▸"
		}
		s := padRight(truncate(fmt.Sprintf("  %s %s (%d)", arrow, clean(l.repo), l.count), m.width), m.width)
		if selected {
			return selectedStyle.Render(s)
		}
		return s
	}
	indent := 0
	if l.repo != "" {
		indent = groupIndent
	}
	return m.rowLine(m.rows[l.row], tw, indent, selected)
}

// rowLine renders "  <mark> <title> <detail> ... <age>" after indent more
// cells, the title padded so that the detail starts at the same cell whatever
// the indent (tw cells of title at no indent), and the age flush with the
// right edge of the terminal.
func (m model) rowLine(r board.Row, tw, indent int, selected bool) string {
	mark := r.Mark
	if mark == "" {
		mark = " "
	}
	w := max(tw-indent, 1)
	left := strings.Repeat(" ", 2+indent) + mark + " " + padRight(truncate(clean(r.Title), w), w) + "  "
	right := padLeft(age(m.now, r.Since), ageWidth)
	room := max(m.width-lipgloss.Width(left)-ageWidth-1, 0)
	detail := truncate(clean(r.Detail), room)
	gap := max(m.width-lipgloss.Width(left)-lipgloss.Width(detail)-ageWidth, 1)
	line := truncate(left+detail+strings.Repeat(" ", gap)+right, m.width)
	if selected {
		return selectedStyle.Render(line)
	}
	return line
}

// detailLines describes the selected row: where it runs, its PR, its session,
// why its PR could not be fetched (prErr), and for a closed session how to
// resume it.
func detailLines(r board.Row, prErr string) []string {
	var parts []string
	for _, s := range []string{r.CWD, prURLOf(r), r.SessionID} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	var out []string
	if len(parts) > 0 {
		out = append(out, "  "+strings.Join(parts, "  "))
	}
	if prErr != "" {
		out = append(out, "  gh: "+firstRunes(clean(prErr), errWidth))
	}
	if r.Closed != nil && r.SessionID != "" {
		cmd := "claude --resume " + shell.Quote(r.SessionID)
		if r.CWD != "" {
			cmd = "cd " + shell.Quote(r.CWD) + " && " + cmd
		}
		out = append(out, "  "+cmd)
	}
	return out
}

func prURLOf(r board.Row) string {
	if r.PR == nil {
		return ""
	}
	return r.PR.URL
}

// footer is two lines, each cut to the terminal width so that neither wraps:
// the gh status with the mouse help at the right edge when both fit, then the
// key help followed by the herdr status and any notice. Only the tail after
// the key help is cut while the keys fit. The mouse help sits on the gh line
// so that it takes no room from the notices.
func (m model) footer() []string {
	gh := truncate(m.ghStatus(), m.width)
	if gap := m.width - lipgloss.Width(gh) - lipgloss.Width(mouseHelp); gap >= 3 {
		gh += strings.Repeat(" ", gap) + mouseHelp
	}

	var extra []string
	switch {
	case m.d.Mux == nil:
		extra = append(extra, "herdr: not detected")
	case m.herdrErr != "":
		extra = append(extra, "herdr: error: "+firstRunes(clean(m.herdrErr), errWidth))
	}
	if m.notice != "" && m.now.Before(m.noticeUntil) {
		extra = append(extra, firstRunes(clean(m.notice), errWidth))
	}
	keys := truncate(m.keyHelp(), m.width)
	if room := m.width - lipgloss.Width(keys); len(extra) > 0 && room > 0 {
		keys += truncate("   "+strings.Join(extra, "  "), room)
	}
	return []string{gh, keys}
}

// keyHelp names what Enter does on the selected line: on a repo header it
// folds or unfolds the group, on a PR row without a tab inside Herdr it starts
// one. It stays short enough for a 40-cell terminal.
func (m model) keyHelp() string {
	if r := m.selected(); r.Pane == nil && r.PR != nil && m.d.Mux != nil {
		return strings.Replace(keyHelp, "Enter focus", "Enter start", 1)
	}
	if l, ok := m.current(); ok && l.kind == lineGroup {
		word := "fold"
		if l.folded {
			word = "unfold"
		}
		return strings.Replace(keyHelp, "Enter focus", "Enter "+word, 1)
	}
	return keyHelp
}

// ghStatus is "gh: ok (2m ago)" or "gh: error: <msg> (cache 12m ago)". The
// message is cut to errWidth runes, and further on a narrow terminal so the
// cache age stays visible.
func (m model) ghStatus() string {
	errMsg := m.viewerErr
	if errMsg == "" && m.failed != nil {
		errMsg = m.failed.Err
	}
	at := m.good.FetchedAt
	if errMsg != "" {
		const prefix = "gh: error: "
		suffix := ""
		if !at.IsZero() {
			suffix = " (cache " + ago(m.now, at) + ")"
		}
		msgRoom := min(errWidth, m.width-lipgloss.Width(prefix)-lipgloss.Width(suffix))
		return prefix + truncate(firstRunes(clean(errMsg), errWidth), max(msgRoom, 1)) + suffix
	}
	if at.IsZero() {
		return "gh: loading"
	}
	return "gh: ok (" + ago(m.now, at) + ")"
}

// age is the short relative time shown at the right of a row: "now", "3m",
// "2h", "1d"; empty when since is unknown.
func age(now, since time.Time) string {
	if since.IsZero() {
		return ""
	}
	d := now.Sub(since)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

func ago(now, t time.Time) string {
	if a := age(now, t); a != "now" {
		return a + " ago"
	}
	return "just now"
}

// clean makes text from agents, transcripts and tools safe to print: escape
// sequences and other control characters are removed, so that they cannot
// drive the terminal, and the rest is flattened to one line.
func clean(s string) string {
	return strings.Join(strings.Fields(stripControls(s)), " ")
}

// stripControls removes ESC sequences (CSI, OSC, DCS, SOS, PM, APC and
// two-byte escapes), their C1 forms, and every other C0, DEL and C1 control.
// Tabs and line breaks become spaces.
func stripControls(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteRune(' ')
		case r == 0x1b:
			i = skipEscape(rs, i)
		case r == 0x9b: // C1 CSI
			i = skipCSI(rs, i+1)
		case r == 0x90 || r == 0x98 || r == 0x9d || r == 0x9e || r == 0x9f: // C1 DCS, SOS, OSC, PM, APC
			i = skipString(rs, i+1)
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			// Dropped.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// skipEscape returns the index of the last rune of the escape sequence that
// starts with the ESC at rs[i].
func skipEscape(rs []rune, i int) int {
	if i+1 >= len(rs) {
		return i
	}
	switch rs[i+1] {
	case '[':
		return skipCSI(rs, i+2)
	case ']', 'P', 'X', '^', '_':
		return skipString(rs, i+2)
	}
	// Intermediate bytes, then one final byte.
	j := i + 1
	for j < len(rs) && rs[j] >= 0x20 && rs[j] <= 0x2f {
		j++
	}
	if j < len(rs) && (rs[j] < 0x20 || rs[j] == 0x7f) {
		return j - 1 // a control interrupts the sequence and is handled on its own
	}
	return min(j, len(rs)-1)
}

// skipCSI returns the index of the final byte of a CSI sequence whose
// parameters start at rs[j].
func skipCSI(rs []rune, j int) int {
	for j < len(rs) && (rs[j] < 0x40 || rs[j] > 0x7e) {
		j++
	}
	return min(j, len(rs)-1)
}

// skipString returns the index of the terminator (BEL, ST or ESC \) of a
// control string whose body starts at rs[j].
func skipString(rs []rune, j int) int {
	for ; j < len(rs); j++ {
		switch {
		case rs[j] == 0x07 || rs[j] == 0x9c:
			return j
		case rs[j] == 0x1b && j+1 < len(rs) && rs[j+1] == '\\':
			return j + 1
		}
	}
	return len(rs) - 1
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// truncate cuts s to at most w display cells, marking a cut with "…".
func truncate(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	if w <= 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if used+rw > w-1 {
			break
		}
		b.WriteRune(r)
		used += rw
	}
	return b.String() + "…"
}

func padRight(s string, w int) string {
	return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
}

func padLeft(s string, w int) string {
	return strings.Repeat(" ", max(w-lipgloss.Width(s), 0)) + s
}
