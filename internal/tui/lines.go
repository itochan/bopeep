package tui

import (
	"slices"

	"github.com/itochan/bopeep/internal/board"
)

// lineKind is what a display line shows.
type lineKind int

const (
	lineColumn lineKind = iota // a column header
	lineGroup                  // a repo header over review rows
	lineRow                    // a board row
)

// groupKey names a repo group. The column is part of it: the same repo can
// have a group in more than one column, and each folds on its own.
type groupKey struct {
	column board.Column
	repo   string
}

// line is one line of the board as displayed.
type line struct {
	kind   lineKind
	column board.Column
	repo   string // lineGroup; and lineRow inside a group
	count  int    // lineColumn, lineGroup: rows under it, folded or not
	row    int    // lineRow: index into the rows
	folded bool   // lineGroup
}

// selectable reports whether the cursor can rest on the line.
func (l line) selectable() bool { return l.kind != lineColumn }

func (l line) key() groupKey { return groupKey{column: l.column, repo: l.repo} }

// groupRepo is the repo a row is grouped under: its PR's repo for a review
// row without a tab or closed session, else "".
func groupRepo(r board.Row) string {
	if r.Pane != nil || r.Closed != nil || r.PR == nil {
		return ""
	}
	return r.PR.Repo
}

// buildLines lays out rows, which come in column order, for display. Each
// column has its header, then its ungrouped rows in their order, then its repo
// groups by repo name, each a header followed by its rows unless folded.
func buildLines(rows []board.Row, folded map[groupKey]bool) []line {
	var out []line
	for i := 0; i < len(rows); {
		col := rows[i].Column
		j := i
		for j < len(rows) && rows[j].Column == col {
			j++
		}
		out = append(out, line{kind: lineColumn, column: col, count: j - i})
		groups := map[string][]int{}
		for k := i; k < j; k++ {
			if repo := groupRepo(rows[k]); repo != "" {
				groups[repo] = append(groups[repo], k)
				continue
			}
			out = append(out, line{kind: lineRow, column: col, row: k})
		}
		repos := make([]string, 0, len(groups))
		for repo := range groups {
			repos = append(repos, repo)
		}
		slices.Sort(repos)
		for _, repo := range repos {
			g := line{kind: lineGroup, column: col, repo: repo, count: len(groups[repo])}
			g.folded = folded[g.key()]
			out = append(out, g)
			if g.folded {
				continue
			}
			for _, k := range groups[repo] {
				out = append(out, line{kind: lineRow, column: col, repo: repo, row: k})
			}
		}
		i = j
	}
	return out
}
