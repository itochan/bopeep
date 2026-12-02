package board

import (
	"fmt"

	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/gh"
)

// facts is what the column rules look at for one row.
type facts struct {
	state  agentState    // stateNone for tabless rows
	ask    *events.Event // active bopeep.ask
	wait   *events.Event // active bopeep.wait
	pr     *gh.PR        // the row's PR
	queued bool          // tabless row for a PR in the review queue
}

// decide applies the column table of spec §8 top-down; the first match wins.
func decide(f facts) (col Column, detail, mark string) {
	sig := gh.SignalNone
	num := 0
	if f.pr != nil {
		sig = gh.Classify(*f.pr)
		num = f.pr.Number
	}
	switch {
	case f.ask != nil:
		return NeedsYou, "ask: " + f.ask.Text, "?"
	case f.state == stateBlocked:
		return NeedsYou, "blocked", "?"
	case f.state == stateWorking:
		return Working, "working", "●"
	case sig == gh.SignalMergedOrClosed:
		word := "merged"
		if f.pr.State == "CLOSED" {
			word = "closed"
		}
		return Cleanup, fmt.Sprintf("#%d %s", num, word), "✗"
	case sig == gh.SignalNewCommits:
		return NeedsYou, fmt.Sprintf("#%d new commits", num), "↻"
	case sig == gh.SignalReRequested:
		return NeedsYou, fmt.Sprintf("#%d re-requested", num), "↻"
	case f.queued:
		return NeedsYou, fmt.Sprintf("review #%d (not started)", num), "?"
	case f.state == stateDone:
		return NeedsYou, "done", "✓"
	case f.wait != nil:
		if f.wait.On == "" {
			return WaitingOnOthers, f.wait.Text, "…"
		}
		return WaitingOnOthers, f.wait.On + ": " + f.wait.Text, "…"
	case sig == gh.SignalWaitingAuthor:
		return WaitingOnOthers, f.pr.Author + ": fix", "…"
	}
	return Idle, "", "○"
}
