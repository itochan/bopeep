// Package closer closes a session's tab from the board (spec §11): it checks
// every pane in the tab for work that closing would lose, records the session
// so it can be resumed, closes the tab, and removes a finished linked worktree
// on request. It never forces git to remove anything.
package closer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/itochan/bopeep/internal/board"
	"github.com/itochan/bopeep/internal/closed"
	"github.com/itochan/bopeep/internal/execx"
	"github.com/itochan/bopeep/internal/gh"
	"github.com/itochan/bopeep/internal/mux"
)

// bottomLines is how many lines at the bottom of a pane are searched for the
// input prompt.
const bottomLines = 15

// Reasons a close needs confirmation, in the order they are reported.
const (
	ReasonUnsentInput        = "unsent input"
	ReasonBlocked            = "blocked"
	ReasonUnansweredQuestion = "unanswered question"
	ReasonOtherWorking       = "another pane in this tab is working"
)

// Reasons a worktree is kept after its tab is closed.
const (
	ReasonNotGit       = "not a git worktree"
	ReasonNotLinked    = "not a linked worktree"
	ReasonNoPR         = "no linked PR"
	ReasonNotMerged    = "PR not merged"
	ReasonUncommitted  = "uncommitted changes"
	ReasonStatusFailed = "git status failed"
)

// Blocker is one reason to ask before closing a tab.
type Blocker struct {
	Reason string
}

// Check looks at every pane in row's tab and returns why closing it would
// lose work: text typed but not sent, a blocked agent, an unanswered
// question, or an agent working in another pane. Panes are listed afresh
// from m; rows supplies the board's view of each session. A pane whose screen
// cannot be read counts as having unsent input.
func Check(ctx context.Context, m mux.Mux, row board.Row, rows []board.Row) ([]Blocker, error) {
	if row.Pane == nil {
		return nil, errors.New("row has no tab")
	}
	tab := row.Pane.TabID
	panes, err := m.Panes(ctx)
	if err != nil {
		return nil, fmt.Errorf("list panes: %w", err)
	}

	found := map[string]bool{}
	for _, p := range panes {
		if p.TabID != tab {
			continue
		}
		lines, err := m.ReadBottom(ctx, p, bottomLines)
		if err != nil || HasUnsentInput(lines) {
			found[ReasonUnsentInput] = true
		}
		if p.Status == mux.StatusBlocked {
			found[ReasonBlocked] = true
		}
		if p.PaneID != row.Pane.PaneID && p.Status == mux.StatusWorking {
			found[ReasonOtherWorking] = true
		}
	}
	for _, r := range rows {
		if r.Pane == nil || r.Pane.TabID != tab {
			continue
		}
		switch {
		case r.Detail == "blocked":
			found[ReasonBlocked] = true
		case strings.HasPrefix(r.Detail, "ask: "):
			found[ReasonUnansweredQuestion] = true
		}
	}

	var out []Blocker
	for _, reason := range []string{ReasonUnsentInput, ReasonBlocked, ReasonUnansweredQuestion, ReasonOtherWorking} {
		if found[reason] {
			out = append(out, Blocker{Reason: reason})
		}
	}
	return out, nil
}

// HasUnsentInput reports whether the last input prompt ("❯") in lines has
// text after it. Dim text (SGR 2) is Claude Code's placeholder, not input, and
// box borders ("│") around the prompt are ignored.
func HasUnsentInput(lines []string) bool {
	for i := len(lines) - 1; i >= 0; i-- {
		cells := parseSGR(lines[i])
		j := 0
		for j < len(cells) && (unicode.IsSpace(cells[j].r) || cells[j].r == '│') {
			j++
		}
		if j == len(cells) || cells[j].r != '❯' {
			continue
		}
		rest := cells[j+1:]
		for len(rest) > 0 {
			if last := rest[len(rest)-1].r; !unicode.IsSpace(last) && last != '│' {
				break
			}
			rest = rest[:len(rest)-1]
		}
		for _, c := range rest {
			if !c.dim && !unicode.IsSpace(c.r) {
				return true
			}
		}
		return false
	}
	return false
}

// cell is one printed rune and whether it was drawn dim.
type cell struct {
	r   rune
	dim bool
}

// parseSGR strips escape sequences from line, tracking SGR 2 (dim) until
// SGR 22 or a reset turns it off.
func parseSGR(line string) []cell {
	var out []cell
	dim := false
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		if rs[i] != '\x1b' {
			out = append(out, cell{r: rs[i], dim: dim})
			continue
		}
		if i+1 >= len(rs) {
			break
		}
		switch rs[i+1] {
		case '[': // CSI: parameters, then a final byte in 0x40–0x7e.
			j := i + 2
			for j < len(rs) && (rs[j] < 0x40 || rs[j] > 0x7e) {
				j++
			}
			if j < len(rs) && rs[j] == 'm' {
				dim = applySGR(string(rs[i+2:j]), dim)
			}
			i = j
		case ']': // OSC: ends at BEL or ST (ESC \).
			j := i + 2
			for j < len(rs) && rs[j] != '\a' && (rs[j] != '\x1b' || j+1 >= len(rs) || rs[j+1] != '\\') {
				j++
			}
			if j < len(rs) && rs[j] == '\x1b' {
				j++
			}
			i = j
		default: // A two-byte escape.
			i++
		}
	}
	return out
}

func applySGR(params string, dim bool) bool {
	for p := range strings.SplitSeq(params, ";") {
		switch p {
		case "", "0", "22":
			dim = false
		case "2":
			dim = true
		}
	}
	return dim
}

// Close records the session in closed.jsonl under stateDir, then closes its
// tab. The record is written first so that the session can be resumed even
// if closing fails; a failed write leaves the tab open.
func Close(ctx context.Context, m mux.Mux, stateDir string, row board.Row, now time.Time) error {
	if row.Pane == nil {
		return errors.New("row has no tab")
	}
	rec := closed.Record{TS: now, SessionID: row.SessionID, CWD: row.CWD, Title: row.Title}
	if rec.CWD == "" {
		rec.CWD = row.Pane.CWD
	}
	if row.PR != nil {
		rec.PRURL = row.PR.URL
	}
	if err := closed.Append(stateDir, rec); err != nil {
		return err
	}
	if err := m.CloseTab(ctx, *row.Pane); err != nil {
		return fmt.Errorf("close tab: %w", err)
	}
	return nil
}

// WorktreeRemovable reports whether cwd is a linked git worktree (not the
// main one) whose PR is merged and which has no uncommitted changes. When it
// is not, the reason says why.
func WorktreeRemovable(ctx context.Context, run execx.Runner, cwd string, pr *gh.PR) (ok bool, reason string) {
	gitDir, err := revParse(ctx, run, cwd, "--git-dir")
	if err != nil {
		return false, ReasonNotGit
	}
	common, err := revParse(ctx, run, cwd, "--git-common-dir")
	if err != nil {
		return false, ReasonNotGit
	}
	if gitDir == common {
		return false, ReasonNotLinked
	}
	if pr == nil {
		return false, ReasonNoPR
	}
	if pr.State != "MERGED" {
		return false, ReasonNotMerged
	}
	out, err := run(ctx, "git", "-C", cwd, "status", "--porcelain")
	if err != nil {
		return false, ReasonStatusFailed
	}
	if strings.TrimSpace(string(out)) != "" {
		return false, ReasonUncommitted
	}
	return true, ""
}

// RemoveWorktree runs `git worktree remove <cwd>` from the main worktree. It
// never passes --force, so git refuses a worktree with changes.
func RemoveWorktree(ctx context.Context, run execx.Runner, cwd string) error {
	common, err := revParse(ctx, run, cwd, "--git-common-dir")
	if err != nil {
		return err
	}
	if _, err := run(ctx, "git", "-C", filepath.Dir(common), "worktree", "remove", cwd); err != nil {
		return fmt.Errorf("git worktree remove: %w", err)
	}
	return nil
}

// revParse returns `git rev-parse --path-format=absolute <flag>` for cwd.
func revParse(ctx context.Context, run execx.Runner, cwd, flag string) (string, error) {
	out, err := run(ctx, "git", "-C", cwd, "rev-parse", "--path-format=absolute", flag)
	if err != nil {
		return "", fmt.Errorf("git rev-parse %s: %w", flag, err)
	}
	return filepath.Clean(strings.TrimSpace(string(out))), nil
}
