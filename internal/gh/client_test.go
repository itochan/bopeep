package gh

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/itochan/bopeep/internal/execx"
)

type call struct{ args []string }

type fakeRunner struct {
	mu    sync.Mutex
	calls []call
	fn    func(args []string) ([]byte, error)
}

func (f *fakeRunner) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, call{append([]string{name}, args...)})
	f.mu.Unlock()
	return f.fn(args)
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name)) //nolint:gosec // test helper reading fixed fixtures
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestViewParsesMyReview(t *testing.T) {
	f := &fakeRunner{fn: func([]string) ([]byte, error) { return readTestdata(t, "pr_view.json"), nil }}
	c := Client{Run: f.run}
	pr, err := c.View(context.Background(), "https://github.com/example/app/pull/7", "bob")
	if err != nil {
		t.Fatal(err)
	}
	if pr.MyReview == nil || pr.MyReview.State != "COMMENTED" || pr.MyReview.CommitOID != "head1" {
		t.Errorf("MyReview = %+v", pr.MyReview)
	}
	if pr.RequestedMe {
		t.Error("team request must not count")
	}
	if pr.Repo != "example/app" || pr.Number != 7 || pr.Author != "carol" || pr.HeadOID != "head2" || pr.State != "OPEN" {
		t.Errorf("pr = %+v", pr)
	}
	alice, _ := c.View(context.Background(), "https://github.com/example/app/pull/7", "alice")
	if alice.MyReview == nil || alice.MyReview.State != "APPROVED" {
		t.Errorf("alice = %+v", alice.MyReview)
	}
	nobody, _ := c.View(context.Background(), "https://github.com/example/app/pull/7", "")
	if nobody.MyReview != nil {
		t.Error("empty me must not match")
	}
}

func TestViewRequestedMeAndMissingCommit(t *testing.T) {
	f := &fakeRunner{fn: func([]string) ([]byte, error) { return readTestdata(t, "pr_view_requested.json"), nil }}
	pr, err := Client{Run: f.run}.View(context.Background(), "https://github.com/example/app/pull/8", "bob")
	if err != nil {
		t.Fatal(err)
	}
	if !pr.RequestedMe || pr.MyReview == nil || pr.MyReview.CommitOID != "" {
		t.Errorf("pr = %+v", pr)
	}
}

func TestReviewQueueQuery(t *testing.T) {
	f := &fakeRunner{fn: func([]string) ([]byte, error) {
		return []byte(`[{"url":"https://github.com/example/app/pull/7"}]`), nil
	}}
	urls, err := Client{Run: f.run}.ReviewQueue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(urls, []string{"https://github.com/example/app/pull/7"}) {
		t.Errorf("urls = %v", urls)
	}
	args := f.calls[0].args
	if !slices.Contains(args, "user-review-requested:@me") || slices.Contains(args, "--review-requested") {
		t.Errorf("args = %v", args)
	}
	if !slices.Contains(args, "--archived=false") {
		t.Errorf("args = %v, want --archived=false", args)
	}
}

func TestReviewedOpenSkipsArchived(t *testing.T) {
	f := &fakeRunner{fn: func([]string) ([]byte, error) { return []byte(`[]`), nil }}
	if _, err := (Client{Run: f.run}).ReviewedOpen(context.Background()); err != nil {
		t.Fatal(err)
	}
	args := f.calls[0].args
	if !slices.Contains(args, "--reviewed-by=@me") || !slices.Contains(args, "--archived=false") {
		t.Errorf("args = %v", args)
	}
}

func TestFetchPartialFailure(t *testing.T) {
	f := &fakeRunner{fn: func(args []string) ([]byte, error) {
		if args[0] == "search" && slices.Contains(args, "--reviewed-by=@me") {
			return nil, errors.New("boom")
		}
		if args[0] == "search" {
			return []byte(`[{"url":"https://github.com/example/app/pull/1"}]`), nil
		}
		return []byte(`{"url":"` + args[2] + `","number":1,"state":"OPEN"}`), nil
	}}
	s := Fetch(context.Background(), Client{Run: f.run}, "bob", nil)
	if len(s.PRs) != 1 || !strings.Contains(s.Err, "boom") {
		t.Errorf("PRs=%d Err=%q", len(s.PRs), s.Err)
	}
	if s.FetchedAt.IsZero() {
		t.Error("FetchedAt unset")
	}
}

func TestFetchPRViewFailureIsNotFatal(t *testing.T) {
	urls := []string{
		"https://github.com/example/app/pull/1",
		"https://github.com/example/app/pull/2",
		"https://github.com/example/app/pull/3",
	}
	f := &fakeRunner{fn: func(args []string) ([]byte, error) {
		switch {
		case args[0] == "search" && slices.Contains(args, "--reviewed-by=@me"):
			return []byte(`[]`), nil
		case args[0] == "search":
			return []byte(`[{"url":"` + urls[0] + `"},{"url":"` + urls[1] + `"},{"url":"` + urls[2] + `"}]`), nil
		case args[2] == urls[1]:
			return nil, &execx.ExitError{
				Name: "gh", Err: errors.New("exit status 1"),
				Stderr: "GraphQL: Could not resolve to a PullRequest with the number of 2. (repository.pullRequest)\nmore detail",
			}
		}
		return []byte(`{"url":"` + args[2] + `","number":1,"state":"OPEN"}`), nil
	}}
	s := Fetch(context.Background(), Client{Run: f.run}, "bob", nil)
	if s.Err != "" {
		t.Errorf("Err = %q, want empty: a PR view failure is not fatal", s.Err)
	}
	if len(s.PRs) != 2 {
		t.Errorf("PRs = %d, want 2", len(s.PRs))
	}
	want := "GraphQL: Could not resolve to a PullRequest with the number of 2. (repository.pullRequest)"
	if got := s.PRErrs[urls[1]]; got != want {
		t.Errorf("PRErrs[%s] = %q, want %q", urls[1], got, want)
	}
	if len(s.PRErrs) != 1 {
		t.Errorf("PRErrs = %v, want only %s", s.PRErrs, urls[1])
	}
	if !slices.Equal(s.Queue, urls) {
		t.Errorf("Queue = %v", s.Queue)
	}
}

func TestGHErrorLeadsWithStderr(t *testing.T) {
	f := &fakeRunner{fn: func([]string) ([]byte, error) {
		return nil, &execx.ExitError{
			Name: "gh", Err: errors.New("exit status 4"),
			Stderr: "  To get started with GitHub CLI, please run:  gh auth login\n  more\n",
		}
	}}
	_, err := Client{Run: f.run}.Viewer(context.Background())
	if err == nil || !strings.HasPrefix(err.Error(), "To get started with GitHub CLI, please run:  gh auth login") {
		t.Errorf("err = %v, want it to lead with gh's stderr", err)
	}
	if strings.Contains(err.Error(), "more") {
		t.Errorf("err = %v, want only the first stderr line", err)
	}
	var ee *execx.ExitError
	if !errors.As(err, &ee) {
		t.Errorf("err = %v does not wrap the ExitError", err)
	}
}

func TestFetchDedup(t *testing.T) {
	u := "https://github.com/example/app/pull/7"
	f := &fakeRunner{fn: func(args []string) ([]byte, error) {
		if args[0] == "search" {
			return []byte(`[{"url":"` + u + `"}]`), nil
		}
		return []byte(`{"url":"` + u + `","number":7,"state":"OPEN"}`), nil
	}}
	s := Fetch(context.Background(), Client{Run: f.run}, "bob", []string{u, "https://github.com/example/app/issues/9"})
	views := 0
	for _, c := range f.calls {
		if c.args[1] == "pr" {
			views++
		}
	}
	if views != 1 || len(s.PRs) != 1 || s.Err != "" {
		t.Errorf("views=%d PRs=%d Err=%q", views, len(s.PRs), s.Err)
	}
}

func TestViewIgnoresSelfReviewOnOwnPR(t *testing.T) {
	// The author replying to review threads leaves a COMMENTED review by the
	// author; that is not the viewer reviewing someone else's work.
	f := &fakeRunner{fn: func([]string) ([]byte, error) {
		return []byte(`{"url":"https://github.com/example/app/pull/9","number":9,"state":"OPEN",` +
			`"author":{"login":"alice"},"headRefOid":"head2",` +
			`"latestReviews":[{"author":{"login":"alice"},"state":"COMMENTED","commit":{"oid":"head1"}}],` +
			`"reviewRequests":[{"__typename":"User","login":"alice"}]}`), nil
	}}
	pr, err := Client{Run: f.run}.View(context.Background(), "https://github.com/example/app/pull/9", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if pr.MyReview != nil || pr.RequestedMe {
		t.Errorf("own PR: MyReview=%+v RequestedMe=%v, want nil/false", pr.MyReview, pr.RequestedMe)
	}
	if got := Classify(pr); got != SignalNone {
		t.Errorf("Classify(own open PR) = %v, want SignalNone", got)
	}
	pr.State = "MERGED"
	if got := Classify(pr); got != SignalMergedOrClosed {
		t.Errorf("Classify(own merged PR) = %v, want SignalMergedOrClosed", got)
	}
}
