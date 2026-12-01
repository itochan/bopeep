package execx

import (
	"context"
	"errors"
	"testing"
)

func TestOSExitErrorKeepsStderr(t *testing.T) {
	_, err := OS(context.Background(), "sh", "-c", "echo oops >&2; exit 3")
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("err = %v, want an *ExitError", err)
	}
	if ee.Stderr != "oops" || ee.Name != "sh" {
		t.Errorf("ExitError = %+v", ee)
	}
	if got, want := err.Error(), "sh: exit status 3: oops"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}
