package wsfacts

import (
	"context"
	"errors"
	"io/fs"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// slowSupplier answers every call only once release is closed, and then
// says the file is not there.
type slowSupplier struct{ release chan struct{} }

func (s slowSupplier) Open(string) (gitobj.File, error) { <-s.release; return nil, fs.ErrNotExist }
func (s slowSupplier) List(string) ([]string, error)    { <-s.release; return nil, nil }

// TestReadObjectGiveUpNoRace: readObject under a deadline that passes while
// the store is stuck. It used to return what the abandoned read wrote into
// a variable it shared with the caller, a data race (seen in testrig via
// ui.loadReview → Gather → readHead → readCommit). Run with -race: the late
// read finishes after readObject returned and must touch nothing the caller
// reads.
func TestReadObjectGiveUpNoRace(t *testing.T) {
	before := runtime.NumGoroutine()
	b := gitobj.NewBudget(context.Background(), 50*time.Millisecond, 0)
	release := make(chan struct{})
	// Released by a timer, not by the test goroutine, so that nothing
	// orders the caller's reads before the late read's writes.
	time.AfterFunc(150*time.Millisecond, func() { close(release) })
	g := &gatherer{b: b, store: gitobj.NewStore(gitobj.SHA1, gitobj.Limits{}, b, slowSupplier{release})}
	typ, data, err := g.readObject(strings.Repeat("ab", 20))
	if !errors.Is(err, gitobj.ErrBudget) || typ != "" || data != nil {
		t.Fatalf("got %q, %d bytes, %v; want nothing and ErrBudget", typ, len(data), err)
	}
	// Wait for the abandoned read to finish, so that a racing write would
	// happen inside this test.
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Fatalf("%d goroutines left, %d before", n, before)
	}
}
