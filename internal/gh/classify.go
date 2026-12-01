package gh

// Signal is why a PR deserves the user's attention on the board.
type Signal int

// Signal values.
const (
	SignalNone Signal = iota
	SignalMergedOrClosed
	SignalNewCommits
	SignalReRequested
	SignalWaitingAuthor
)

// Classify decides which Signal a PR raises for the viewer.
func Classify(pr PR) Signal {
	if pr.State == "MERGED" || pr.State == "CLOSED" {
		return SignalMergedOrClosed
	}
	if pr.MyReview == nil {
		return SignalNone
	}
	if pr.RequestedMe {
		return SignalReRequested
	}
	if pr.MyReview.CommitOID != "" && pr.MyReview.CommitOID != pr.HeadOID {
		return SignalNewCommits
	}
	switch pr.MyReview.State {
	case "CHANGES_REQUESTED", "COMMENTED":
		return SignalWaitingAuthor
	}
	return SignalNone
}
