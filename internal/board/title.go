package board

import (
	"regexp"
	"strings"

	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/mux"
	"github.com/itochan/bopeep/internal/transcript"
)

const (
	promptTitleRunes = 40
	shortIDLen       = 8
)

var digitsRe = regexp.MustCompile(`^[0-9]+$`)

// sessionTitle picks a session's display name in the order of spec §8, falling
// back to the short session id, or the short pane id for a pane without a
// known session, so a row is never blank.
func sessionTitle(id string, p mux.Pane, evs []events.Event, tr transcript.Info) string {
	if t := lastText(evs, events.EventTitle); t != "" {
		return t
	}
	if tr.CustomTitle != "" {
		return tr.CustomTitle
	}
	if l := strings.TrimSpace(p.TabLabel); l != "" && !digitsRe.MatchString(l) {
		return l
	}
	if tr.AITitle != "" {
		return tr.AITitle
	}
	if lp := strings.Join(strings.Fields(tr.LastPrompt), " "); lp != "" {
		if r := []rune(lp); len(r) > promptTitleRunes {
			return string(r[:promptTitleRunes])
		}
		return lp
	}
	if id == "" {
		return shortID(p.PaneID)
	}
	return shortID(id)
}

func shortID(id string) string {
	if len(id) > shortIDLen {
		return id[:shortIDLen]
	}
	return id
}
