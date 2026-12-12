package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Review rv/awayone-r1 (BIG): on a tab whose folder was removed (away question
// armed on a dirty save, then undone back to clean), cmd-S refuses, yet
// SaveDocs (Save all) and the close prompt modal (ModalText after Save all)
// still quote "Save again: create <path> if nothing is there" from Status().
func TestZZAwayone1CleanAwaySaveAllAndModalOfferSaveAgain(t *testing.T) {
	w := hostKeysWorkspace(t)
	s := newSurface(t, w)
	s.settle()

	sub := filepath.Join(w.cfg.Root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(sub, "f.txt")
	if err := os.WriteFile(p, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(nopHost{}, "sub/f.txt", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	doc := w.cur.doc

	w.cur.ed.TextInput().ReplaceText(0, 0, "MINE ")
	if err := os.RemoveAll(sub); err != nil {
		t.Fatal(err)
	}
	if !doc.Save(false) {
		t.Fatal("premise: dirty save did not start")
	}
	doc.WaitSave()

	if _, err := w.cur.ed.Exec(nopHost{}, "edit.undo", view.Args{}); err != nil {
		t.Fatal(err)
	}
	if doc.Modified() {
		t.Fatal("premise: undo did not return tab to clean")
	}

	res := w.SaveDocs(context.Background(), []*view.Document{doc})
	if len(res) != 1 || res[0].Outcome != FileRefused {
		t.Fatalf("premise: SaveDocs = %+v, want single FileRefused", res)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatalf("SaveDocs on clean away tab created %s", p)
	}
	if strings.Contains(res[0].Why, "Save again") {
		t.Errorf("SaveDocs on clean away tab quotes Save again: %+v", res[0])
	}

	w.OpenCloseModal(nopHost{}, CloseQuit, nil, func(Outcome) {})
	w.TestAnswerCloseModal(ChooseSaveAll)
	s.until("modal save-all finished", func() bool {
		return w.modal != nil && !w.modal.busy && len(w.modal.left) > 0
	})
	if modal := w.ModalText(); strings.Contains(modal, "Save again") {
		t.Errorf("close modal after Save all on clean away tab quotes Save again:\n%s", modal)
	}
}
