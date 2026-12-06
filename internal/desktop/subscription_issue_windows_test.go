package desktop

import (
	"errors"
	"fmt"
	"testing"

	"relayloom/internal/infrastructure/delivery"
)

// TestSubscriptionIssueSeparatesDeniedFromConflict pins the two remedies apart:
// a port another program holds is fixed by closing that program or changing the
// port, while a port the account may not bind is only fixed by changing the
// port. Sharing one code would show the user the wrong action.
func TestSubscriptionIssueSeparatesDeniedFromConflict(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"denied", fmt.Errorf("bind: %w", delivery.ErrPortDenied), "SUBSCRIPTION_PORT_DENIED"},
		{"conflict", fmt.Errorf("bind: %w", delivery.ErrPortConflict), "SUBSCRIPTION_PORT_CONFLICT"},
		{"conflict with owner", &delivery.ConflictError{Port: 7891, Owner: "other.exe (PID 42)"}, "SUBSCRIPTION_PORT_CONFLICT"},
		{"other", errors.New("listener closed"), "DELIVERY_UNAVAILABLE"},
	}
	for _, tc := range cases {
		if got := subscriptionIssueFor(tc.err); got != tc.want {
			t.Errorf("%s: subscriptionIssueFor = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestSubscriptionIssueCodesHaveDiagnostics keeps every code the mapping can
// produce resolvable to user-facing text. A code without a dictionary entry
// falls back to UNKNOWN, which tells the user nothing about the remedy.
func TestSubscriptionIssueCodesHaveDiagnostics(t *testing.T) {
	for _, code := range []string{"SUBSCRIPTION_PORT_CONFLICT", "SUBSCRIPTION_PORT_DENIED", "DELIVERY_UNAVAILABLE"} {
		reason, impact, action := diagnosticMessage(code)
		if reason == "" || impact == "" || action == "" {
			t.Errorf("%s: missing diagnostic text (reason=%q impact=%q action=%q)", code, reason, impact, action)
		}
		if reason == unknownReason(t) {
			t.Errorf("%s: fell back to the UNKNOWN diagnostic", code)
		}
	}
}

func unknownReason(t *testing.T) string {
	t.Helper()
	reason, _, _ := diagnosticMessage("NO_SUCH_CODE_FOR_TEST")
	return reason
}
