package embed

import (
	"context"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Seed 68 of TestH13CloseStateModel: the full tier on editor 69c88d56c
// failed (H) at step 119, "close a.go": "b.go shows saved, discarded with no
// save asked since (a retired save)", every file clean, Unsaved []. It did
// not reproduce alone. The step is closeR95 answering the modal's Discard
// all; under load one file's discard (its reload) passes the close's bound
// (CloseWait, 300 ms in the model), so the outcome is CloseSaveFailed with
// that file Left. The model then calls discardedBehind on EVERY file not in
// Left, h13Files over, which sets unsavedSince also for a clean file the
// modal never held: b.go, whose last save did land and which rightly shows
// saved. The red is the model's bookkeeping, not the editor's.

// h13s68Store holds the model's disk Reads of one file while armed: the
// discard's reload of it then passes the close's bound.
type h13s68Store struct {
	*h13Store
	mu   sync.Mutex
	file string
	gate chan struct{}
}

func (s *h13s68Store) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	gate := s.gate
	held := gate != nil && strings.HasSuffix(name, "/"+s.file)
	s.mu.Unlock()
	if held {
		select {
		case <-gate:
		case <-time.After(5 * time.Second):
		}
	}
	return s.h13Store.Read(ctx, name)
}

func (s *h13s68Store) arm(file string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.file, s.gate = file, make(chan struct{})
}

func (s *h13s68Store) disarm() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gate != nil {
		close(s.gate)
		s.gate = nil
	}
}

// h13s68DiscardAll is a rand whose first Intn(4) is 2: closeR95's choice,
// the modal's Discard all.
func h13s68DiscardAll(t *testing.T) *rand.Rand {
	for s := int64(1); s < 1000; s++ {
		if rand.New(rand.NewSource(s)).Intn(4) == 2 {
			return rand.New(rand.NewSource(s))
		}
	}
	t.Fatal("no seed answers Discard all")
	return nil
}

// TestZZH13S68DiscardAllLeftCleanFileSaved is seed 68's failure in four
// steps, its one timing forced: b.go typed and saved (it shows saved, its
// words on disk); a.go typed; close, answered Discard all, with a.go's
// discard held past the close's bound (a.go Left, CloseSaveFailed). b.go
// was clean and never in the modal: nothing of it was discarded and its
// save is not retired, so "saved" is true. The model's (H) fails it.
func TestZZH13S68DiscardAllLeftCleanFileSaved(t *testing.T) {
	files := map[string]string{}
	for _, f := range h13Files {
		files["/mem/ws/"+f] = "package x\n\nvar " + strings.TrimSuffix(f, ".go") + " = 0\n"
	}
	m := &h13Run{t: t, st: &h13Store{memStore: newMemStore(files), next: map[string]string{}, hold: make(chan struct{})},
		dir: t.TempDir(), words: map[string][]string{}, discarded: map[string]bool{}, discardedAt: map[string]uint64{}, landed: map[string]string{},
		unsavedSince: map[string]bool{}, ghostTook: map[string]map[string]bool{}, ghostAsked: map[string]map[string]bool{}}
	st := &h13s68Store{h13Store: m.st}
	m.store = st
	if err := m.open(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		st.disarm()
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		m.show(f)
	}
	status := func(f string) (s view.SaveState) {
		m.onWS(func(ws *ui.Workspace, _ port.Host) {
			if d := ws.DocumentOf(f); d != nil {
				s, _ = d.Status()
			}
		})
		return s
	}
	m.rng = rand.New(rand.NewSource(1))
	for _, o := range []h13Op{{"type", "b.go"}, {"save", "b.go"}, {"type", "a.go"}} {
		if err := m.step(o); err != nil {
			t.Fatalf("%v: %v", o, err)
		}
	}
	if s := status("b.go"); s != view.SaveSaved || len(m.offDisk("b.go")) > 0 {
		t.Fatalf("setup: b.go status %v, off disk %v; want saved, all on disk", s, m.offDisk("b.go"))
	}
	bDisk := m.disk("b.go")

	// close, answered Discard all; a.go's discard (its reload) held past
	// CloseWait: a.go is Left, the outcome CloseSaveFailed, the model
	// answers Cancel and checks
	aWords, ed := len(m.words["a.go"]), m.ed
	st.arm("a.go")
	m.rng = h13s68DiscardAll(t)
	err := m.step(h13Op{"close", "a.go"})
	st.disarm()
	// the witness of CloseSaveFailed with a.go Left: the answer was
	// Discard all, yet the same editor is open with a.go Unsaved and the
	// model kept a.go's word (a close that ended would have reopened a
	// fresh editor with nothing unsaved)
	left := len(m.words["a.go"]) == aWords && aWords > 0 && slices.Contains(m.ed.Unsaved(), "a.go") && m.ed == ed
	t.Logf("close: a.go left %v; b.go unsavedSince %v, status %v, disk unchanged %v; err %v; %s",
		left, m.unsavedSince["b.go"], status("b.go"), m.disk("b.go") == bDisk, err, m.states())
	if !left {
		t.Fatalf("the forced timing was not reached: a.go not Left (err %v)", err)
	}
	// the editor is right: b.go was never discarded, its save landed
	if m.disk("b.go") != bDisk || status("b.go") != view.SaveSaved {
		t.Fatalf("b.go changed under the close: disk %q status %v", m.disk("b.go"), status("b.go"))
	}
	if err != nil {
		t.Fatalf("the model fails a true \"saved\" (premise: discardedBehind on every file not Left): %v", err)
	}
}
