package embed

import (
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// TestZZFabClose1DiscardAllSaysUnsavedOfTextItDropped is the product half
// of the full tier's H13 red of 2026-12-10 (seed 68, step 119), cut to its
// cause (notes/design/2026-12-10-close-model.md).
//
// a.go has a save that hangs and a word typed since; c.go has a word typed.
// A host's RequestClose opens the close modal; the person answers Discard
// all. a.go is dropped at once over its save (ui discardOverSaves) and its
// discard reload starts; c.go goes through DiscardDocs. If a.go's reload
// has loaded the file's text while its flight's own look is still reading
// (a slow disk: forced here, a.go's second read takes 400 ms), the modal's
// result counts a.go as neither clean nor "discarded over a save" and
// tells the host CloseSaveFailed, a.go "refused: unsaved", and keeps the
// modal open: of a file whose text it has already dropped.
//
// Promised (R95, R97): a close answered Discard all closes, and what the
// editor says of a file is true of it. It fails on editor 27d48940a: the
// known bug "with two unsaved files, one of them with a save hanging,
// Discard all can report the hung one as unsaved" (notes/KNOWN-LIMITS.md).
func TestZZFabClose1DiscardAllSaysUnsavedOfTextItDropped(t *testing.T) {
	files := map[string]string{}
	for _, f := range h13Files {
		files["/mem/ws/"+f] = "package x\n\nvar " + strings.TrimSuffix(f, ".go") + " = 0\n"
	}
	dir, err := os.MkdirTemp("", "fabclose1-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	m := &h13Run{t: t, st: &h13Store{memStore: newMemStore(files), next: map[string]string{}, hold: make(chan struct{})},
		dir: dir, words: map[string][]string{}, discarded: map[string]bool{}, discardedAt: map[string]uint64{}, landed: map[string]string{},
		unsavedSince: map[string]bool{}, ghostTook: map[string]map[string]bool{}, ghostAsked: map[string]map[string]bool{},
		rng: rand.New(rand.NewSource(1))}
	slow := &h13SlowStore{h13Store: m.st, file: "a.go", slowRead: 2, delay: 400 * time.Millisecond}
	m.store = slow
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
	for _, o := range []h13Op{{"hang", "a.go"}, {"type", "a.go"}, {"save", "a.go"}, {"type", "a.go"}, {"type", "c.go"}} {
		if err := m.step(o); err != nil {
			t.Fatalf("setup, %s: %v", o, err)
		}
	}
	if err := m.timeoutErr(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	typed := map[string]string{"a.go": m.words["a.go"][len(m.words["a.go"])-1], "c.go": m.words["c.go"][0]}

	m.ed.RequestClose()
	if !m.waitModal(true) {
		t.Fatalf("RequestClose over unsaved files opened no close modal; now %s", m.states())
	}
	slow.armed.Store(true) // a.go's reads from here: 1 the discard reload's, 2 its flight's look (slow)
	defer slow.armed.Store(false)
	m.onWS(func(ws *ui.Workspace, _ port.Host) { ws.TestAnswerCloseModal(ui.ChooseDiscardAll) })
	var o CloseOutcome
	select {
	case o = <-m.outcomes:
	case <-time.After(10 * time.Second):
		t.Fatalf("no outcome after Discard all; now %s", m.states())
	}
	if o.Kind == ClosedDiscarded {
		return
	}
	// what the editor said of each file it left, against the file's buffer
	var lies []string
	for _, r := range o.Left {
		text, open := m.text(r.Path)
		if w := typed[r.Path]; w != "" && (!open || !strings.Contains(text, w+"\n")) {
			lies = append(lies, r.Path+" said \""+r.Outcome.String()+": "+r.Why+"\", its text "+w+" already dropped")
		}
	}
	var modal bool
	m.onWS(func(ws *ui.Workspace, _ port.Host) {
		if modal = ws.CloseModalOpen(); modal {
			ws.TestAnswerCloseModal(ui.ChooseCancel) // let the test end
		}
	})
	t.Fatalf("a close answered Discard all did not close: outcome %+v, modal still open %v\nfalse statements: %q\nnow %s", o, modal, lies, m.states())
}
