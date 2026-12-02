// Package gh finds and classifies the user's code-review work through the gh CLI.
package gh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/itochan/bopeep/internal/execx"
)

const (
	ghTimeout      = 20 * time.Second
	maxConcurrency = 4
)

// now is the clock used for Snapshot.FetchedAt; tests may replace it.
var now = time.Now

var prURLRe = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/pull/(\d+)$`)

// Review is the viewer's latest review on a PR.
type Review struct {
	State     string
	CommitOID string
}

// PR is the review-relevant state of a pull request.
type PR struct {
	URL         string
	Repo        string // owner/repo
	Number      int
	Title       string
	Author      string
	State       string // OPEN, MERGED or CLOSED
	HeadOID     string
	MyReview    *Review // nil when the viewer has not reviewed
	RequestedMe bool    // requested as an individual, not via a team
}

// Snapshot is the result of one fetch round. Err is a failure that makes the
// snapshot incomplete (the viewer or a search); PRErrs maps the URL of each
// PR that could not be viewed to a short message, which affects only that PR.
type Snapshot struct {
	FetchedAt time.Time
	Queue     []string
	PRs       map[string]PR
	Err       string
	PRErrs    map[string]string `json:",omitempty"`
}

// Client talks to GitHub through gh.
type Client struct {
	Run execx.Runner
}

// cmdError is a failed gh command. Its message leads with what gh said, which
// says more than the command line.
type cmdError struct {
	stderr string // first line of gh's stderr, or empty
	msg    string
	err    error
}

func (e *cmdError) Error() string { return e.msg }

func (e *cmdError) Unwrap() error { return e.err }

func (c Client) gh(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, ghTimeout)
	defer cancel()
	out, err := c.Run(ctx, "gh", args...)
	if err != nil {
		cmd := "gh " + strings.Join(args[:min(len(args), 2)], " ")
		var ee *execx.ExitError
		if errors.As(err, &ee) {
			if line, _, _ := strings.Cut(strings.TrimSpace(ee.Stderr), "\n"); strings.TrimSpace(line) != "" {
				line = strings.TrimSpace(line)
				return nil, &cmdError{stderr: line, msg: line + " (" + cmd + ")", err: err}
			}
		}
		return nil, &cmdError{msg: cmd + ": " + err.Error(), err: err}
	}
	return out, nil
}

// shortMessage is gh's own first line of stderr when err carries one, else
// the whole message.
func shortMessage(err error) string {
	var ce *cmdError
	if errors.As(err, &ce) && ce.stderr != "" {
		return ce.stderr
	}
	return err.Error()
}

// Viewer returns the authenticated user's login.
func (c Client) Viewer(ctx context.Context) (string, error) {
	out, err := c.gh(ctx, "api", "user", "--jq", ".login")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (c Client) search(ctx context.Context, args ...string) ([]string, error) {
	out, err := c.gh(ctx, args...)
	if err != nil {
		return nil, err
	}
	var items []struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(out, &items); err != nil {
		return nil, fmt.Errorf("gh %s: decode: %w", strings.Join(args, " "), err)
	}
	urls := make([]string, 0, len(items))
	for _, it := range items {
		urls = append(urls, it.URL)
	}
	return urls, nil
}

// ReviewQueue returns open PRs where the viewer's own review is requested.
// PRs in archived repositories are skipped: they stay open forever and can
// no longer be reviewed.
func (c Client) ReviewQueue(ctx context.Context) ([]string, error) {
	return c.search(ctx, "search", "prs", "user-review-requested:@me", "--state", "open", "--archived=false", "--json", "url", "--limit", "100")
}

// ReviewedOpen returns open PRs the viewer has reviewed, skipping archived
// repositories like ReviewQueue.
func (c Client) ReviewedOpen(ctx context.Context) ([]string, error) {
	return c.search(ctx, "search", "prs", "--reviewed-by=@me", "--state", "open", "--archived=false", "--json", "url", "--limit", "100")
}

type viewJSON struct {
	URL    string `json:"url"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
	HeadRefOid    string `json:"headRefOid"`
	LatestReviews []struct {
		Author struct {
			Login string `json:"login"`
		} `json:"author"`
		State  string `json:"state"`
		Commit *struct {
			OID string `json:"oid"`
		} `json:"commit"`
	} `json:"latestReviews"`
	ReviewRequests []struct {
		Typename string `json:"__typename"`
		Login    string `json:"login"`
	} `json:"reviewRequests"`
}

// View fetches one PR and resolves the viewer's (me) review and request state.
func (c Client) View(ctx context.Context, url, me string) (PR, error) {
	out, err := c.gh(ctx, "pr", "view", url, "--json", "url,number,title,state,author,headRefOid,latestReviews,reviewRequests")
	if err != nil {
		return PR{}, err
	}
	var v viewJSON
	if err := json.Unmarshal(out, &v); err != nil {
		return PR{}, fmt.Errorf("gh pr view %s: decode: %w", url, err)
	}
	pr := PR{
		URL: v.URL, Number: v.Number, Title: v.Title, State: v.State,
		Author: v.Author.Login, HeadOID: v.HeadRefOid,
	}
	if pr.URL == "" {
		pr.URL = url
	}
	if m := prURLRe.FindStringSubmatch(url); m != nil {
		pr.Repo = m[1] + "/" + m[2]
	}
	// On the viewer's own PR, their reviews are replies to review threads and
	// not reviews of someone else's work.
	if me == "" || pr.Author == me {
		return pr, nil
	}
	for _, r := range v.LatestReviews {
		if r.Author.Login != me {
			continue
		}
		rev := &Review{State: r.State}
		if r.Commit != nil {
			rev.CommitOID = r.Commit.OID
		}
		pr.MyReview = rev
	}
	for _, rr := range v.ReviewRequests {
		if rr.Typename == "User" && rr.Login == me {
			pr.RequestedMe = true
		}
	}
	return pr, nil
}

// Fetch gathers the review queue, reviewed PRs and the linked PRs, viewing each
// distinct PR with bounded concurrency. Failures are partial: whatever could be
// fetched is returned. Err holds the first search error; a PR that cannot be
// viewed (a linked issue number, a repository without access) is recorded in
// PRErrs and does not fail the snapshot.
func Fetch(ctx context.Context, c Client, me string, linked []string) Snapshot {
	var errs []string
	queue, err := c.ReviewQueue(ctx)
	if err != nil {
		errs = append(errs, err.Error())
	}
	reviewed, err := c.ReviewedOpen(ctx)
	if err != nil {
		errs = append(errs, err.Error())
	}

	seen := map[string]bool{}
	var urls []string
	for _, group := range [][]string{queue, reviewed, linked} {
		for _, u := range group {
			if prURLRe.MatchString(u) && !seen[u] {
				seen[u] = true
				urls = append(urls, u)
			}
		}
	}
	sort.Strings(urls)

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		prs      = make(map[string]PR, len(urls))
		viewErrs = map[string]string{}
		sem      = make(chan struct{}, maxConcurrency)
	)
	for _, u := range urls {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			pr, err := c.View(ctx, u, me)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				viewErrs[u] = shortMessage(err)
				return
			}
			prs[u] = pr
		}()
	}
	wg.Wait()

	s := Snapshot{FetchedAt: now(), Queue: queue, PRs: prs}
	if len(viewErrs) > 0 {
		s.PRErrs = viewErrs
	}
	if len(errs) > 0 {
		s.Err = errs[0]
	}
	return s
}
