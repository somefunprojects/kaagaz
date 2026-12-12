package embed

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// TestCloseDropS68CleanFileLeftSaved restates seed 68's forcing test
// (TestZZH13S68DiscardAllLeftCleanFileSaved, skipped by name: its forced
// timing, a.go Left by a Discard all whose discard read outlasted the
// close's bound, cannot happen since Discard all reads nothing). Its
// promise stands: b.go, typed and saved, is clean and never in the prompt;
// the close answered Discard all neither drops nor stops anything of it,
// so its words stay on disk, it showed saved, and the model's (H) holds
// (b.go is not marked discarded or unsaved since). a.go, typed, is
// dropped and the close goes through.
func TestCloseDropS68CleanFileLeftSaved(t *testing.T) {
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
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		m.show(f)
	}
	m.rng = rand.New(rand.NewSource(1))
	for _, o := range []h13Op{{"type", "b.go"}, {"save", "b.go"}, {"type", "a.go"}} {
		if err := m.step(o); err != nil {
			t.Fatalf("%v: %v", o, err)
		}
	}
	var s view.SaveState
	m.onWS(func(ws *ui.Workspace, _ port.Host) {
		if d := ws.DocumentOf("b.go"); d != nil {
			s, _ = d.Status()
		}
	})
	if s != view.SaveSaved || len(m.offDisk("b.go")) > 0 {
		t.Fatalf("setup: b.go status %v, off disk %v; want saved, all on disk", s, m.offDisk("b.go"))
	}
	bDisk, ed := m.disk("b.go"), m.ed
	m.rng = h13s68DiscardAll(t)
	if err := m.step(h13Op{"close", "a.go"}); err != nil {
		t.Fatalf("the close answered Discard all: %v", err)
	}
	if m.ed == ed {
		t.Fatalf("the close answered Discard all did not close; now %s", m.states())
	}
	if m.disk("b.go") != bDisk || m.unsavedSince["b.go"] || len(m.offDisk("b.go")) > 0 {
		t.Fatalf("b.go changed under the close: disk %q (was %q), unsavedSince %v, off disk %v", m.disk("b.go"), bDisk, m.unsavedSince["b.go"], m.offDisk("b.go"))
	}
}
