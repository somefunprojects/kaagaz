package remote_test

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/guardscan"
)

// R100: every exported method of the link (Client) and of its Store starts
// with the guard (a panic in it is the link's: lost, with the reason), and
// every call of a host callback (ClientOptions' Dial, OnState,
// OnMachineChanged, OnReconnect, OnLookupStatus, OnPanic) goes through the
// host-call wrapper (safego.Host or a deferred safego.CatchHost), panic
// handlers included.
func TestEveryExportedMethodIsGuarded(t *testing.T) {
	bad, seen, err := guardscan.Unguarded(".", []string{"Client", "remoteStore"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if seen < 25 {
		t.Fatalf("only %d exported methods found", seen)
	}
	if len(bad) > 0 {
		t.Errorf("%d exported methods without the guard:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

func TestEveryHostCallIsWrapped(t *testing.T) {
	bad, seen, err := guardscan.HostCallsOutside(".", []string{"Dial", "OnState", "OnMachineChanged", "OnReconnect", "OnLookupStatus", "OnPanic"})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 6 {
		t.Fatalf("only %d host calls found: the scan is not reading the package", seen)
	}
	if len(bad) > 0 {
		t.Errorf("%d host calls outside the host-call wrapper:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}
