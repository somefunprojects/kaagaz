package embed

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/guardscan"
)

// R100 (review round): every call into host code (an Options callback:
// OnEvent, OpenElsewhere, OnCloseOutcome, HostKey, OnFocus, OnFocusOut,
// OnHostPress, Deliver) goes through the host-call wrapper (safego.Host, or
// a deferred safego.CatchHost before a call R101's scan must read), panic
// handlers included.
func TestEveryHostCallIsWrapped(t *testing.T) {
	bad, seen, err := guardscan.HostCallsOutside(".", []string{"OnEvent", "OpenElsewhere", "OnCloseOutcome", "HostKey", "OnFocus", "OnFocusOut", "OnHostPress", "Deliver"})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 8 {
		t.Fatalf("only %d host calls found: the scan is not reading the package", seen)
	}
	if len(bad) > 0 {
		t.Errorf("%d host calls outside the host-call wrapper:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}
