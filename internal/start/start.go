// Package start decides where to open a tab for a pull request: in a Herdr
// workspace already working in the repository, or in a new workspace at the
// clone ghq knows, when ghq is installed.
package start

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/itochan/bopeep/internal/execx"
	"github.com/itochan/bopeep/internal/mux"
	"github.com/itochan/bopeep/internal/repo"
)

// ErrNoClone means no local clone of the repository was found.
var ErrNoClone = errors.New("no local clone")

// Target is where to open the tab: a workspace and the clone to start in. An
// empty WorkspaceID means a new workspace at CWD.
type Target struct {
	WorkspaceID string
	CWD         string
}

// Locate finds a local clone of ownerRepo (github.com). A workspace with panes
// in that repository wins, the one with most such panes first, ties broken by
// workspace ID; the tab then starts in the repository's main clone. Otherwise,
// when lookPath finds ghq, the clone `ghq list -p -e` prints is used in a new
// workspace. Otherwise it returns ErrNoClone.
func Locate(ctx context.Context, run execx.Runner, lookPath func(string) (string, error),
	panes []mux.Pane, ownerRepo string,
) (Target, error) {
	if t, ok := fromPanes(ctx, run, panes, ownerRepo); ok {
		return t, nil
	}
	if _, err := lookPath("ghq"); err != nil {
		return Target{}, ErrNoClone
	}
	out, err := run(ctx, "ghq", "list", "-p", "-e", "github.com/"+ownerRepo)
	if err != nil {
		return Target{}, fmt.Errorf("ghq list: %w", err)
	}
	for line := range strings.Lines(string(out)) {
		if dir := strings.TrimSpace(line); dir != "" {
			return Target{CWD: dir}, nil
		}
	}
	return Target{}, ErrNoClone
}

func fromPanes(ctx context.Context, run execx.Runner, panes []mux.Pane, ownerRepo string) (Target, bool) {
	type ws struct {
		id    string
		clone string
		count int
	}
	byID := map[string]*ws{}
	cloneOf := map[string]string{} // CWD → main clone in ownerRepo, or ""
	for _, p := range panes {
		if p.CWD == "" || p.WorkspaceID == "" {
			continue
		}
		clone, seen := cloneOf[p.CWD]
		if !seen {
			clone = matchingClone(ctx, run, p.CWD, ownerRepo)
			cloneOf[p.CWD] = clone
		}
		if clone == "" {
			continue
		}
		w := byID[p.WorkspaceID]
		if w == nil {
			w = &ws{id: p.WorkspaceID, clone: clone}
			byID[p.WorkspaceID] = w
		}
		w.count++
	}
	if len(byID) == 0 {
		return Target{}, false
	}
	all := make([]*ws, 0, len(byID))
	for _, w := range byID {
		all = append(all, w)
	}
	best := slices.MinFunc(all, func(a, b *ws) int {
		return cmp.Or(cmp.Compare(b.count, a.count), cmp.Compare(a.id, b.id))
	})
	return Target{WorkspaceID: best.id, CWD: best.clone}, true
}

// matchingClone returns the main clone of the repository cwd is in when its
// origin is ownerRepo, or "".
func matchingClone(ctx context.Context, run execx.Runner, cwd, ownerRepo string) string {
	clone, err := repo.MainClone(ctx, run, cwd)
	if err != nil {
		return ""
	}
	r, err := repo.Origin(ctx, run, clone)
	if err != nil || !strings.EqualFold(r, ownerRepo) {
		return ""
	}
	return clone
}

// Spec is the tab to open at t for pull request number of ownerRepo: labelled
// "#N" in an existing workspace, or named after the repository when it creates
// a workspace, running `claude -w '#N'`.
func Spec(t Target, ownerRepo string, number int) mux.OpenSpec {
	label := fmt.Sprintf("#%d", number)
	if t.WorkspaceID == "" {
		label = ownerRepo[strings.LastIndex(ownerRepo, "/")+1:]
	}
	return mux.OpenSpec{
		WorkspaceID: t.WorkspaceID,
		CWD:         t.CWD,
		Label:       label,
		Command:     fmt.Sprintf("claude -w '#%d'", number),
	}
}
