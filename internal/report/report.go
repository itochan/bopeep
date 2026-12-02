// Package report implements the commands an agent runs to report its own
// state (title, ask, wait, link) to bopeep.
package report

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/hook"
)

// ErrNoSession means the current Claude Code session could not be determined.
var ErrNoSession = errors.New("bopeep: cannot find the current session (CLAUDE_CODE_SESSION_ID not set and no event for this pane)")

var (
	urlRef  = regexp.MustCompile(`^https://github\.com/[^/\s]+/[^/\s]+/(pull|issues)/\d+$`)
	slugRef = regexp.MustCompile(`^[^/\s#]+/[^/\s#]+#\d+$`)
)

// ResolveSession returns the session id of the caller: CLAUDE_CODE_SESSION_ID
// if set, otherwise the session whose latest event in the caller's pane is
// the most recent.
func ResolveSession(getenv func(string) string, all map[string][]events.Event) (string, error) {
	if id := getenv("CLAUDE_CODE_SESSION_ID"); id != "" {
		return id, nil
	}
	pane := getenv("HERDR_PANE_ID")
	if pane == "" {
		pane = getenv("TMUX_PANE")
	}
	if pane == "" {
		return "", ErrNoSession
	}
	var best events.Event
	found := false
	for _, evs := range all {
		for _, ev := range evs {
			if ev.Pane == nil || ev.Pane.PaneID != pane {
				continue
			}
			if !found || ev.TS.After(best.TS) {
				best, found = ev, true
			}
		}
	}
	if !found {
		return "", ErrNoSession
	}
	return best.SessionID, nil
}

// Title records what the session is doing.
func Title(env hook.Env, text string) error {
	return write(env, events.Event{Event: events.EventTitle, Text: text})
}

// Ask records a question waiting on the human.
func Ask(env hook.Env, text string) error {
	return write(env, events.Event{Event: events.EventAsk, Text: text})
}

// Wait records that the next move belongs to on.
func Wait(env hook.Env, on, text string) error {
	return write(env, events.Event{Event: events.EventWait, On: on, Text: text})
}

// Link records the PR or issue the session is tied to. ref is a GitHub
// pull/issue URL or owner/repo#N and is stored as given.
func Link(env hook.Env, ref string) error {
	if !urlRef.MatchString(ref) && !slugRef.MatchString(ref) {
		return fmt.Errorf("bopeep: %q is not a GitHub PR/issue URL or owner/repo#N", ref)
	}
	return write(env, events.Event{Event: events.EventLink, Link: ref})
}

func write(env hook.Env, ev events.Event) error {
	all, err := events.LoadAll(env.StateDir)
	if err != nil {
		return err
	}
	id, err := ResolveSession(env.Getenv, all)
	if err != nil {
		return err
	}
	ev.TS = env.Now()
	ev.SessionID = id
	return events.Append(env.StateDir, ev)
}
