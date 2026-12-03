package board

import (
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/mux"
	"github.com/itochan/bopeep/internal/transcript"
)

// agentState is the state of the agent behind a row. Tabless rows have none.
type agentState int

const (
	stateNone agentState = iota
	stateIdle
	stateWorking
	stateBlocked
	// stateDone is only set from Herdr, which knows whether the user has seen
	// the result. Hook-derived done carries no such knowledge and becomes
	// stateIdle (spec §8).
	stateDone
)

func fromHerdr(s mux.Status) (agentState, bool) {
	switch s {
	case mux.StatusIdle:
		return stateIdle, true
	case mux.StatusWorking:
		return stateWorking, true
	case mux.StatusBlocked:
		return stateBlocked, true
	case mux.StatusDone:
		return stateDone, true
	}
	return stateNone, false
}

// fromHook maps a hook event to the state it sets. bopeep.* events and
// Notifications other than permission prompts set nothing.
func fromHook(ev events.Event) (agentState, bool) {
	switch ev.Event {
	case "SessionStart", "Stop", "SessionEnd":
		return stateIdle, true
	case "UserPromptSubmit", "PostToolUse":
		return stateWorking, true
	case "Notification":
		if ev.NotificationType == "permission_prompt" {
			return stateBlocked, true
		}
	}
	return stateNone, false
}

// agentStateOf decides the state of a pane's session and since when it holds.
// evs must be sorted by TS ascending.
func agentStateOf(p mux.Pane, evs []events.Event) (agentState, time.Time) {
	if st, ok := fromHerdr(p.Status); ok {
		var latest time.Time
		for _, ev := range evs {
			if ev.TS.After(latest) {
				latest = ev.TS
			}
		}
		return st, latest
	}
	st, since := stateIdle, time.Time{}
	found := false
	for _, ev := range evs {
		next, ok := fromHook(ev)
		if !ok {
			continue
		}
		if !found || next != st {
			st, since, found = next, ev.TS, true
		}
	}
	return st, since
}

// activeReport returns the latest event named name when no UserPromptSubmit
// follows it. evs must be sorted by TS ascending.
func activeReport(evs []events.Event, name string) *events.Event {
	for i := len(evs) - 1; i >= 0; i-- {
		switch evs[i].Event {
		case "UserPromptSubmit":
			return nil
		case name:
			ev := evs[i]
			return &ev
		}
	}
	return nil
}

func lastText(evs []events.Event, name string) string {
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Event == name {
			return evs[i].Text
		}
	}
	return ""
}

var (
	pullRe  = regexp.MustCompile(`^https://github\.com/([^/\s]+)/([^/\s]+)/pull/(\d+)$`)
	issueRe = regexp.MustCompile(`^https://github\.com/[^/\s]+/[^/\s]+/issues/\d+$`)
	slugRe  = regexp.MustCompile(`^([^/\s#]+)/([^/\s#]+)#(\d+)$`)
)

func pullURL(repo string, number int) string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", repo, number)
}

// normalizeLink turns a reported link into a PR URL, or reports it as an
// issue (display only). Anything else yields neither.
func normalizeLink(link string) (pr, issue string) {
	switch {
	case pullRe.MatchString(link):
		return link, ""
	case issueRe.MatchString(link):
		return "", link
	}
	if m := slugRe.FindStringSubmatch(link); m != nil {
		return "https://github.com/" + m[1] + "/" + m[2] + "/pull/" + m[3], ""
	}
	return "", ""
}

// linkOf picks the session's link: the last bopeep.link, else the last PR in
// the transcript, else worktree (the PR of the session's claude -w worktree).
func linkOf(evs []events.Event, tr transcript.Info, worktree string) (pr, issue string) {
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Event == events.EventLink {
			return normalizeLink(evs[i].Link)
		}
	}
	if n := len(tr.PRs); n > 0 {
		ref := tr.PRs[n-1]
		if p, _ := normalizeLink(ref.URL); p != "" {
			return p, ""
		}
		if ref.Repo != "" && ref.Number > 0 {
			return pullURL(ref.Repo, ref.Number), ""
		}
	}
	return worktree, ""
}

// prNumber extracts N from a PR URL, or 0.
func prNumber(url string) int {
	m := pullRe.FindStringSubmatch(url)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[3])
	return n
}

// prRepo extracts owner/repo from a PR URL, or "".
func prRepo(url string) string {
	m := pullRe.FindStringSubmatch(url)
	if m == nil {
		return ""
	}
	return m[1] + "/" + m[2]
}
