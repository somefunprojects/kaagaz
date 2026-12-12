package fyneembed

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/guardscan"
)

// R100 (review round): every exported function and method of the package
// starts with the guard, and every call into host code (the callbacks the
// host gave New, the canvas's typed-key handlers, the app's theme: Color,
// Font; port.Color is a conversion) goes through the host-call wrapper (safego.Host), so a host's
// panic is reported as the host's and the editor runs on.
func TestEveryExportedFuncIsGuarded(t *testing.T) {
	bad, seen, err := guardscan.Unguarded(".", []string{"Pane", "paneRenderer"}, []string{"New", "ThemeFromFyne"})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 17 {
		t.Fatalf("only %d exported functions found", seen)
	}
	if len(bad) > 0 {
		t.Errorf("%d exported functions without the guard:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

func TestEveryHostCallIsWrapped(t *testing.T) {
	bad, seen, err := guardscan.HostCallsOutside(".", []string{"hostKey", "hostOut", "hostFocus", "OnHostPress", "OnTypedRune", "OnTypedKey", "Color", "Font", "!port.Color"})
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
