package mux

import "context"

// Fake is an in-memory Mux for tests. It is not safe for concurrent use.
type Fake struct {
	PanesVal []Pane
	Bottom   map[string][]string // keyed by pane ID
	Calls    []string            // recorded "focus <TabID>" / "close <TabID>" / "open <Label>"
	FocusErr map[string]error    // Focus's error, keyed by tab ID
	Opened   []OpenSpec          // Open's specs, in order
	OpenPane Pane                // what Open returns
	OpenErr  error               // Open's error
}

var _ Mux = (*Fake)(nil)

// Name returns "fake".
func (f *Fake) Name() string { return "fake" }

// Panes returns PanesVal.
func (f *Fake) Panes(context.Context) ([]Pane, error) { return f.PanesVal, nil }

// Focus records the call and returns FocusErr for the tab.
func (f *Fake) Focus(_ context.Context, p Pane) error {
	f.Calls = append(f.Calls, "focus "+p.TabID)
	return f.FocusErr[p.TabID]
}

// Open records the call and returns OpenPane and OpenErr.
func (f *Fake) Open(_ context.Context, s OpenSpec) (Pane, error) {
	f.Calls = append(f.Calls, "open "+s.Label)
	f.Opened = append(f.Opened, s)
	return f.OpenPane, f.OpenErr
}

// CloseTab records the call.
func (f *Fake) CloseTab(_ context.Context, p Pane) error {
	f.Calls = append(f.Calls, "close "+p.TabID)
	return nil
}

// ReadBottom returns the canned lines for the pane.
func (f *Fake) ReadBottom(_ context.Context, p Pane, _ int) ([]string, error) {
	return f.Bottom[p.PaneID], nil
}
