// Package repo knows where a GitHub repository lives on disk: the owner/repo
// of a clone's origin, and the worktrees `claude -w '#N'` creates for pull
// requests.
package repo

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/itochan/bopeep/internal/execx"
)

var remoteRe = regexp.MustCompile(`^(?:https://github\.com/|ssh://git@github\.com/|git@github\.com:)([^/\s]+)/([^/\s]+?)(?:\.git)?/?$`)

// ParseRemote returns owner/repo of a github.com remote URL in its https,
// ssh:// or scp-like form.
func ParseRemote(url string) (string, bool) {
	m := remoteRe.FindStringSubmatch(strings.TrimSpace(url))
	if m == nil {
		return "", false
	}
	return m[1] + "/" + m[2], true
}

// worktreeRe matches the worktree `claude -w '#N'` creates for pull request N:
// <clone>/.claude/worktrees/pr-<N>, possibly followed by a subdirectory.
var worktreeRe = regexp.MustCompile(`^(.*)/\.claude/worktrees/pr-(\d+)(?:/|$)`)

// WorktreePR reports whether cwd is in a Claude Code PR worktree, and if so
// the clone it belongs to and the PR number.
func WorktreePR(cwd string) (clone string, number int, ok bool) {
	m := worktreeRe.FindStringSubmatch(filepath.ToSlash(cwd))
	if m == nil || m[1] == "" {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return filepath.Clean(filepath.FromSlash(m[1])), n, true
}

// Origin returns owner/repo of dir's origin remote. A non-GitHub origin is an
// error.
func Origin(ctx context.Context, run execx.Runner, dir string) (string, error) {
	out, err := run(ctx, "git", "-C", dir, "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	r, ok := ParseRemote(string(out))
	if !ok {
		return "", fmt.Errorf("origin of %s is not a GitHub repository", dir)
	}
	return r, nil
}

// MainClone returns the main checkout of the repository dir is in, which for a
// linked worktree is the clone it was added from.
func MainClone(ctx context.Context, run execx.Runner, dir string) (string, error) {
	out, err := run(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common := strings.TrimSpace(string(out))
	if common == "" {
		return "", fmt.Errorf("%s: no git directory", dir)
	}
	return filepath.Dir(common), nil
}

// Cache remembers Origin per clone, failures included, so git runs once per
// clone. It is safe for concurrent use.
type Cache struct {
	run execx.Runner
	mu  sync.Mutex
	m   map[string]string
}

// NewCache returns a Cache that runs git through run. A nil run resolves
// nothing.
func NewCache(run execx.Runner) *Cache {
	return &Cache{run: run, m: map[string]string{}}
}

// Origin returns owner/repo of clone's origin, or "" when it has none.
func (c *Cache) Origin(ctx context.Context, clone string) string {
	if c == nil || c.run == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if r, ok := c.m[clone]; ok {
		return r
	}
	r, _ := Origin(ctx, c.run, clone)
	c.m[clone] = r
	return r
}
