package gh

import "testing"

func TestClassify(t *testing.T) {
	rev := func(state, oid string) *Review { return &Review{State: state, CommitOID: oid} }
	tests := []struct {
		name string
		pr   PR
		want Signal
	}{
		{"merged", PR{State: "MERGED", MyReview: rev("APPROVED", "a"), HeadOID: "a"}, SignalMergedOrClosed},
		{"closed", PR{State: "CLOSED"}, SignalMergedOrClosed},
		{"no review", PR{State: "OPEN", HeadOID: "a", RequestedMe: true}, SignalNone},
		{"re-requested", PR{State: "OPEN", HeadOID: "a", MyReview: rev("COMMENTED", "a"), RequestedMe: true}, SignalReRequested},
		{"new commits", PR{State: "OPEN", HeadOID: "b", MyReview: rev("APPROVED", "a")}, SignalNewCommits},
		{"changes requested", PR{State: "OPEN", HeadOID: "a", MyReview: rev("CHANGES_REQUESTED", "a")}, SignalWaitingAuthor},
		{"commented", PR{State: "OPEN", HeadOID: "a", MyReview: rev("COMMENTED", "a")}, SignalWaitingAuthor},
		{"commented without oid", PR{State: "OPEN", HeadOID: "a", MyReview: rev("COMMENTED", "")}, SignalWaitingAuthor},
		{"approved same head", PR{State: "OPEN", HeadOID: "a", MyReview: rev("APPROVED", "a")}, SignalNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.pr); got != tt.want {
				t.Errorf("Classify = %v, want %v", got, tt.want)
			}
		})
	}
}
