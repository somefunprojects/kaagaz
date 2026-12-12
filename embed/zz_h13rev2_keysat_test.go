package embed

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

func newH13Rev2Run(t *testing.T) *h13Run {
	t.Helper()
	files := map[string]string{}
	for _, f := range h13Files {
		files["/mem/ws/"+f] = "package x\n\nvar " + strings.TrimSuffix(f, ".go") + " = 0\n"
	}
	return &h13Run{
		t:            t,
		st:           &h13Store{memStore: newMemStore(files), next: map[string]string{}, hold: make(chan struct{})},
		dir:          t.TempDir(),
		words:        map[string][]string{},
		discarded:    map[string]bool{},
		discardedAt:  map[string]uint64{},
		landed:       map[string]string{},
		unsavedSince: map[string]bool{},
		ghostTook:    map[string]map[string]bool{},
		ghostAsked:   map[string]map[string]bool{},
		rng:          rand.New(rand.NewSource(1)),
	}
}

// TestZZH13Rev2KeysAtWrongFile shows that h13KeysAt(ws, f) returns "file" even
// when another file is shown in the file pane (ws.Document() != ws.DocumentOf(f)),
// because the fallback `return ws.Focus()` returns "file" whenever the
// `d != nil && ws.Document() == d` case does not match. As a result,
// typeWord("b.go") passes its pre-typing agreement check and types into a.go
// before failing after the edit.
func TestZZH13Rev2KeysAtWrongFile(t *testing.T) {
	m := newH13Rev2Run(t)
	if err := m.open(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		m.ed.CloseDiscard()
		<-m.ed.Done()
		m.st.release()
	}()
	for _, f := range h13Files {
		if !m.show(f) {
			t.Fatalf("initial show(%s) failed", f)
		}
	}
	if !m.show("a.go") {
		t.Fatal("show(a.go) failed")
	}

	var got string
	m.onWS(func(ws *ui.Workspace, _ port.Host) {
		got = h13KeysAt(ws, "b.go")
	})
	if got == "file" {
		t.Fatalf("h13KeysAt(ws, \"b.go\") = %q while a.go is shown; must not report \"file\" for another document", got)
	}

	beforeA, _ := m.text("a.go")
	_ = m.typeWord("b.go")
	afterA, _ := m.text("a.go")
	if afterA != beforeA {
		t.Fatalf("typeWord(\"b.go\") typed into a.go despite pre-typing check (before %q, after %q)", beforeA, afterA)
	}
}
