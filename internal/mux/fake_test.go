package mux_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/itochan/bopeep/internal/mux"
)

func TestFakeRecordsCalls(t *testing.T) {
	f := &mux.Fake{Bottom: map[string][]string{"w1:p1": {"x"}}}
	p := mux.Pane{PaneID: "w1:p1", TabID: "w1:t1"}
	ctx := context.Background()
	_ = f.Focus(ctx, p)
	_ = f.CloseTab(ctx, p)
	if want := []string{"focus w1:t1", "close w1:t1"}; !reflect.DeepEqual(f.Calls, want) {
		t.Fatalf("calls = %v", f.Calls)
	}
	if got, _ := f.ReadBottom(ctx, p, 5); !reflect.DeepEqual(got, []string{"x"}) || f.Name() != "fake" {
		t.Fatalf("got %v", got)
	}
}
