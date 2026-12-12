package embed

// Host-crash review (2026-11-26): embed already treats a panic in the
// host's Deliver as an error (callDeliver), and ui wraps every foreign call
// made on a goroutine it owns (ui DECISIONS 8). The same host code called
// on embed's own goroutines (the events goroutine, the close-outcome
// goroutine, an Open's goroutine) is not wrapped: one panic there ends the
// host process from a goroutine the host never started. (A host can guard
// its own callbacks; Deliver's precedent says it should not have to.) Each
// of the three behavioural tests below panics the test binary today.

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// OnEvent is called on embed's events goroutine. A panic in it must not end
// the process (Deliver's is turned into an error; this one is not).
func TestZZHostCrashOnEventPanicStaysInEditor(t *testing.T) {
	hcLax(t)
	var calls atomic.Int32
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: localRoot(t), OnEvent: func(ev Event) {
		if calls.Add(1) == 1 {
			panic("host OnEvent bug")
		}
	}}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	_ = ed.Attach(1)
	if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first event", func() bool { return calls.Load() >= 1 })
	time.Sleep(200 * time.Millisecond) // the events goroutine has run the callback
	ed.CloseDiscard()
	<-ed.Done()
}

// OnCloseOutcome is called on a goroutine embed starts (tell). A panic in
// it must not end the process.
func TestZZHostCrashOnCloseOutcomePanicStaysInEditor(t *testing.T) {
	hcLax(t)
	told := make(chan struct{})
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: localRoot(t), OnCloseOutcome: func(CloseOutcome) {
		close(told)
		panic("host OnCloseOutcome bug")
	}}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	_ = ed.Attach(1)
	ed.RequestClose()
	<-told
	time.Sleep(200 * time.Millisecond) // the panic has had time to end the process
	<-ed.Done()
}

// panicStatStore is a host Store whose Stat panics (a bug in the host's
// store, or one it wraps). ui's reads of the same Store are guarded; the
// Stat an Open makes on embed's own goroutine is not.
type panicStatStore struct{ *memStore }

func (panicStatStore) Stat(context.Context, string) (filestore.Identity, error) {
	panic("host Store.Stat bug")
}

func TestZZHostCrashStorePanicInOpenStaysInEditor(t *testing.T) {
	hcLax(t)
	h := &host{t: t}
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: "/ws", Store: panicStatStore{newMemStore(map[string]string{"a.go": sample})}, OnEvent: h.onEvent}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	_ = ed.Attach(1)
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the Open to fail with an error", func() bool { return len(h.seen(EvOpenFailed)) > 0 })
	ed.CloseDiscard()
	<-ed.Done()
}

// Source check: every goroutine embed starts goes through internal/safego
// (as ui's source test requires for ui), so a panic on it is reported to
// the host instead of ending the process. Listed: each bare `go` statement.
func TestZZHostCrashEmbedGoroutinesAreGuarded(t *testing.T) {
	var bare []string
	for _, dir := range []string{".", "fyne"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			fset := token.NewFileSet()
			af, err := parser.ParseFile(fset, f, src, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(af, func(n ast.Node) bool {
				if g, ok := n.(*ast.GoStmt); ok {
					bare = append(bare, fset.Position(g.Pos()).String())
				}
				return true
			})
		}
	}
	if len(bare) > 0 {
		t.Errorf("%d goroutines started without safego (a panic on them ends the host):\n%s", len(bare), strings.Join(bare, "\n"))
	}
}
