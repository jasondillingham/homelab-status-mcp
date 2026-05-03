package mcp

import (
	"errors"
	"fmt"
	"testing"
)

// TestExitErrorMatchesAsTarget — runOnHost callers use errors.As to detect
// "remote command exited non-zero" so they can treat it as a normal "no
// state" answer rather than a failure (reboot_required is the canonical
// example). Lock that contract in.
func TestExitErrorMatchesAsTarget(t *testing.T) {
	original := &ExitError{
		Host:     "thor",
		Command:  "cat /var/run/reboot-required",
		ExitCode: 1,
		Stderr:   "cat: /var/run/reboot-required: No such file or directory",
	}
	// Exercise both bare and wrapped — production callers may receive either.
	cases := []struct {
		name string
		err  error
	}{
		{"bare", original},
		{"wrapped", fmt.Errorf("layer above: %w", original)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got *ExitError
			if !errors.As(c.err, &got) {
				t.Fatalf("errors.As did not match *ExitError")
			}
			if got.ExitCode != 1 || got.Host != "thor" {
				t.Errorf("got %+v, want host=thor exit=1", got)
			}
		})
	}
}

// TestExitErrorMessageStable — the Error() string format is part of the
// contract for callers that just propagate or display the error (didn't opt
// in to errors.As). Drift in this format would change every "command failed"
// message a user sees in the MCP transcript.
func TestExitErrorMessageStable(t *testing.T) {
	e := &ExitError{
		Host:     "mini",
		Command:  "test -f /var/run/reboot-required",
		ExitCode: 1,
		Stderr:   "",
	}
	want := "test -f /var/run/reboot-required on mini exited 1: "
	if got := e.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// TestTransportErrorNotMatchedAsExitError — a non-ExitError must NOT match
// the *ExitError target. Otherwise a transport error (SSH dial, ctx cancel)
// would be mistaken for "remote command exited non-zero" and silently
// downgraded to "no state" — exactly the bug the typed error fixes.
func TestTransportErrorNotMatchedAsExitError(t *testing.T) {
	transport := errors.New("ssh dial thor: connection refused")
	var got *ExitError
	if errors.As(transport, &got) {
		t.Errorf("plain errors.New should not match *ExitError target; got %+v", got)
	}
}
