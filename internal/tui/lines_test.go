package tui

import (
	"fmt"
	"testing"

	"github.com/itochan/bopeep/internal/board"
	"github.com/itochan/bopeep/internal/closed"
	"github.com/itochan/bopeep/internal/gh"
	"github.com/itochan/bopeep/internal/mux"
)

func TestBuildLines(t *testing.T) {
	review := func(col board.Column, repo string, n int) board.Row {
		return board.Row{Column: col, Title: fmt.Sprintf("#%d", n), PR: &gh.PR{Repo: repo, Number: n}}
	}
	rows := []board.Row{
		{Column: board.NeedsYou, SessionID: "s1", Pane: &mux.Pane{PaneID: "p1"}},
		review(board.NeedsYou, "b/x", 1),
		review(board.NeedsYou, "a/y", 2),
		review(board.NeedsYou, "b/x", 3),
		review(board.NeedsYou, "", 0), // repo unknown: stays ungrouped
		review(board.WaitingOnOthers, "b/x", 4),
	}
	// show renders lines compactly: C<col>/<count>, G<repo>/<count>[+], R<row>.
	show := func(ls []line) []string {
		var out []string
		for _, l := range ls {
			switch l.kind {
			case lineColumn:
				out = append(out, fmt.Sprintf("C%d/%d", l.column, l.count))
			case lineGroup:
				s := fmt.Sprintf("G%s/%d", l.repo, l.count)
				if l.folded {
					s += "+"
				}
				out = append(out, s)
			case lineRow:
				out = append(out, fmt.Sprintf("R%d", l.row))
			}
		}
		return out
	}

	tests := []struct {
		name   string
		rows   []board.Row
		folded map[groupKey]bool
		want   []string
	}{
		{
			name: "unfolded",
			rows: rows,
			want: []string{
				"C0/5", "R0", "R4", "Ga/y/1", "R2", "Gb/x/2", "R1", "R3",
				"C1/1", "Gb/x/1", "R5",
			},
		},
		{
			name:   "folded group hides its rows only in its column",
			rows:   rows,
			folded: map[groupKey]bool{{column: board.NeedsYou, repo: "b/x"}: true},
			want: []string{
				"C0/5", "R0", "R4", "Ga/y/1", "R2", "Gb/x/2+",
				"C1/1", "Gb/x/1", "R5",
			},
		},
		{name: "no rows", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := show(buildLines(tt.rows, tt.folded))
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("buildLines =\n  %v\nwant\n  %v", got, tt.want)
			}
		})
	}
}

func TestGroupRepo(t *testing.T) {
	pr := &gh.PR{Repo: "o/r"}
	tests := []struct {
		name string
		row  board.Row
		want string
	}{
		{"tabless review", board.Row{PR: pr}, "o/r"},
		{"session with PR", board.Row{PR: pr, Pane: &mux.Pane{}}, ""},
		{"closed session with PR", board.Row{PR: pr, Closed: &closed.Record{}}, ""},
		{"no PR", board.Row{}, ""},
	}
	for _, tt := range tests {
		if got := groupRepo(tt.row); got != tt.want {
			t.Errorf("%s: groupRepo = %q, want %q", tt.name, got, tt.want)
		}
	}
}
