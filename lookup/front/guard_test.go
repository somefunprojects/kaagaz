package front

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/guardscan"
)

// R100: every exported method of a Handle (what an editor calls of the
// lookups service) starts with the guard: a panic in it marks the service
// dead and the call returns ErrDead, never reaching the editor's caller.
func TestEveryHandleMethodIsGuarded(t *testing.T) {
	bad, seen, err := guardscan.Unguarded(".", []string{"Handle"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if seen < 12 {
		t.Fatalf("only %d exported methods found", seen)
	}
	if len(bad) > 0 {
		t.Errorf("%d Handle methods without the guard:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}
