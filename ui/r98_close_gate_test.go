package ui

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// R97 and R98 (owner's front rulings, 2026-11-26): a save in flight is
// unsaved until its outcome is known, and from a close's "nothing unsaved"
// check until the editor is shut, nothing changes a buffer or writes a
// file. The standalone window's side (MayClose, the modal, tab close).

// blockStore holds the Replace of one name until release; fail makes it
// fail then.
func blockStore(t *testing.T, orig *memStore, name string, fail bool) (*hydroReplaceStore, chan struct{}, func()) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	t.Cleanup(open)
	st := &hydroReplaceStore{memStore: orig, onReplace: func(ctx context.Context, n string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
		if strings.HasSuffix(n, "/"+name) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			if fail {
				return filestore.Result{}, errors.New("permission denied")
			}
		}
		return orig.Replace(ctx, n, expect, hash, data, opt)
	}}
	return st, entered, open
}

func waitCh(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("premise: %s never happened", what)
	}
}

// renameOnly answers a rename with edits to the files of edits only (path
// -> text the edit is made on), after release.
func renameOnly(files map[string]string, asked chan struct{}, release chan struct{}) RenameFunc {
	return func(ctx context.Context, r RenameRequest) (RenameResult, error) {
		select {
		case asked <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
			return RenameResult{}, ctx.Err()
		}
		var res RenameResult
		for path, text := range files {
			var edits []RenameTextEdit
			for i := 0; ; {
				j := strings.Index(text[i:], "Foo")
				if j < 0 {
					break
				}
				edits = append(edits, RenameTextEdit{Start: i + j, End: i + j + 3, NewText: r.NewName})
				i += j + 3
			}
			res.Files = append(res.Files, RenameFileEdit{Path: path, DiskHash: sha256.Sum256([]byte(text)), Edits: edits})
		}
		return res, nil
	}
}

// A gopls answer that arrives after the quit's check passed is dropped
// whole: a.go keeps its text and b.go is not written (never b.go renamed
// on disk and a.go dropped).
func TestR98RenameAnswerAfterTheQuitCheckIsDropped(t *testing.T) {
	const a = "package p\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
	w, m, s := newMemWorkspace(t, map[string]string{"a.go": a, "b.go": renameSampleB}, "a.go", nil)
	asked, release := make(chan struct{}, 1), make(chan struct{})
	w.SetRename(renameOnly(map[string]string{"a.go": a, "b.go": renameSampleB}, asked, release))
	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	waitCh(t, asked, "the rename asked gopls")
	if !w.MayClose() {
		t.Fatalf("premise: nothing unsaved and the quit was refused: %q", w.ModalText())
	}
	close(release)
	w.loaders.Wait() // the answer is posted
	for range 5 {
		s.frame()
	}
	if w.DocumentOf("a.go").Modified() {
		t.Error("the rename's answer changed a.go after the quit's check: its text is dropped at the close")
	}
	if got := m.get(memRoot + "/b.go"); got != renameSampleB {
		t.Errorf("b.go was written after the quit's check: %q", got)
	}
	s.typ("typed")
	if w.DocumentOf("a.go").Modified() {
		t.Error("a key typed after the quit's check changed a.go")
	}
}

// A rename writing an unopened file holds the gate: the quit waits for the
// whole apply (the modal says so), then goes on by itself.
func TestR98QuitWaitsForARenamesFilesThenGoesOn(t *testing.T) {
	const a = "package p\n\nfunc Baz() int {\n\treturn 1\n}\n"
	quits := 0
	var entered chan struct{}
	var wrote func()
	w, m, s := newMemWorkspace(t, map[string]string{"a.go": a, "b.go": renameSampleB}, "a.go", func(c *Config) {
		c.Quit = func() { quits++ }
		c.Store, entered, wrote = blockStore(t, c.Store.(*memStore), "b.go", false)
	})
	asked, release := make(chan struct{}, 1), make(chan struct{})
	close(release)
	w.SetRename(renameOnly(map[string]string{"b.go": renameSampleB}, asked, release))
	caretOn(t, w, s, "Baz() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	for deadline := time.Now().Add(5 * time.Second); ; {
		select {
		case <-entered:
		default:
			if time.Now().After(deadline) {
				t.Fatal("premise: the rename never wrote b.go")
			}
			s.frame() // the answer lands at a frame
			time.Sleep(time.Millisecond)
			continue
		}
		break
	}
	if w.MayClose() {
		t.Fatal("the quit went ahead while the rename was writing b.go: a close mid-apply leaves it half on disk")
	}
	if txt := w.ModalText(); !strings.Contains(txt, "renaming") {
		t.Errorf("the modal does not say what it waits for: %q", txt)
	}
	wrote()
	s.until("the quit going on", func() bool { return quits == 1 })
	if got := m.get(memRoot + "/b.go"); !strings.Contains(got, "Bar()") {
		t.Errorf("b.go %q", got)
	}
	if w.MayClose() != true {
		t.Error("the quit's own MayClose was refused")
	}
}

// R97: cmd-S, then cmd-Q while it is written: the editor stays up and says
// so; once saved, the quit goes on by itself.
func TestR97QuitWaitsForTheSaveThenGoesOn(t *testing.T) {
	quits := 0
	var entered chan struct{}
	var release func()
	w, m, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(c *Config) {
		c.Quit = func() { quits++ }
		c.Store, entered, release = blockStore(t, c.Store.(*memStore), "a.go", false)
	})
	s.settle()
	s.typ("// typed\n")
	s.frame()
	if !w.DocumentOf("a.go").Save(false) {
		t.Fatal("premise: no save")
	}
	waitCh(t, entered, "the save reached the store")
	if w.MayClose() {
		t.Fatal("the quit went ahead before the save's outcome was known")
	}
	if txt := w.ModalText(); !strings.HasPrefix(txt, "Saving a.go…") {
		t.Errorf("the modal does not say it is saving: %q", txt)
	}
	w.MayClose() // quit pressed twice: joins
	release()
	s.until("the quit going on", func() bool { return quits > 0 })
	if quits != 1 {
		t.Errorf("quit %d times", quits)
	}
	if got := m.get(memRoot + "/a.go"); got != "// typed\npackage a\n" {
		t.Errorf("on disk %q", got)
	}
}

// R97: the save fails: the quit is cancelled and the modal names the file
// as unsaved with why.
func TestR97QuitDuringAFailingSaveNamesItInTheModal(t *testing.T) {
	quits := 0
	var entered chan struct{}
	var release func()
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(c *Config) {
		c.Quit = func() { quits++ }
		c.Store, entered, release = blockStore(t, c.Store.(*memStore), "a.go", true)
	})
	s.settle()
	s.typ("// typed\n")
	s.frame()
	w.DocumentOf("a.go").Save(false)
	waitCh(t, entered, "the save reached the store")
	if w.MayClose() {
		t.Fatal("the quit went ahead before the save's outcome was known")
	}
	release()
	s.until("the save's failure", func() bool { return w.DocumentOf("a.go").SaveFailure() != "" })
	for range 3 {
		s.frame()
	}
	if quits != 0 {
		t.Fatal("the save failed and the program quit")
	}
	if txt := w.ModalText(); !strings.Contains(txt, "a.go: unsaved") || !strings.Contains(txt, "a.go not saved: permission denied") {
		t.Errorf("the modal does not name the failed save with why: %q", txt)
	}
}

// R97: a tab closed while its save is written waits, says so, and closes
// once saved.
func TestR97TabCloseWaitsForTheSave(t *testing.T) {
	var entered chan struct{}
	var release func()
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"}, "a.go", func(c *Config) {
		c.Store, entered, release = blockStore(t, c.Store.(*memStore), "b.go", false)
	})
	s.settle()
	s.open("b.go")
	s.typ("x")
	s.frame()
	w.DocumentOf("b.go").Save(false)
	waitCh(t, entered, "the save reached the store")
	if err := w.CloseFile(s.h, "b.go"); err != errAsking {
		t.Fatalf("CloseFile during the save: %v", err)
	}
	if txt := w.ModalText(); !strings.HasPrefix(txt, "Saving b.go…") {
		t.Errorf("modal %q", txt)
	}
	release()
	s.until("the tab closing", func() bool { t := w.tabs["b.go"]; return t == nil || w.fileTab(t) == nil })
	if w.CloseModalOpen() {
		t.Error("the modal stayed open")
	}
}

// R97: a save that hangs: the editor stays open, and Discard all is the
// person's explicit way out; the quit then goes on.
func TestR97HungSaveDiscardAllQuits(t *testing.T) {
	quits := 0
	var entered chan struct{}
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(c *Config) {
		c.Quit = func() { quits++ }
		c.SaveWait = 50 * time.Millisecond
		c.Store, entered, _ = blockStore(t, c.Store.(*memStore), "a.go", false) // released only at cleanup
	})
	s.settle()
	s.typ("x")
	s.frame()
	w.DocumentOf("a.go").Save(false)
	waitCh(t, entered, "the save reached the store")
	if w.MayClose() {
		t.Fatal("closed over a hung save")
	}
	for range 3 {
		s.frame()
	}
	if quits != 0 || !w.CloseModalOpen() {
		t.Fatal("the editor did not stay open behind the hung save")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	s.until("the quit after Discard all", func() bool { return quits == 1 })
}

// R97: a tab closed while its save hangs: Discard all is the explicit way
// out; the tab closes and the modal does not stay up to swallow the keys
// (h13 seed 2: a word typed after it was lost).
func TestR97HungSaveTabCloseDiscardAllCloses(t *testing.T) {
	var entered chan struct{}
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"}, "a.go", func(c *Config) {
		c.SaveWait = 50 * time.Millisecond
		c.Store, entered, _ = blockStore(t, c.Store.(*memStore), "b.go", false) // released only at cleanup
	})
	s.settle()
	s.open("b.go")
	s.typ("x")
	s.frame()
	w.DocumentOf("b.go").Save(false)
	waitCh(t, entered, "the save reached the store")
	if err := w.CloseFile(s.h, "b.go"); err != errAsking {
		t.Fatalf("CloseFile during the hung save: %v", err)
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	s.until("the tab closing after Discard all", func() bool { t := w.tabs["b.go"]; return t == nil || w.fileTab(t) == nil })
	if w.CloseModalOpen() {
		t.Fatalf("the modal stayed up: %q", w.ModalText())
	}
	s.typ("y")
	if !strings.HasPrefix(w.DocumentOf("a.go").Buf.Snapshot().Text().String(), "y") {
		t.Error("a key after the tab closed did not reach a.go")
	}
}

// BIG 3 of the embed read review (front: Cancel means nothing more is
// discarded from that moment), restated for the close model (2026-12-10,
// Discard all belongs to the close): Discard all reads nothing and ends the
// prompt at once; a quit that cannot go on (no Quit here) drops nothing,
// so when the hung reads finally answer, the text typed stays, the
// person's.
func TestR97CancelAfterATimedOutDiscardAllKeepsTheText(t *testing.T) {
	var g *gatedReadStore
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"}, "a.go", func(c *Config) {
		c.SaveWait = 50 * time.Millisecond
		g = &gatedReadStore{memStore: c.Store.(*memStore)}
		c.Store = g
	})
	s.settle()
	s.typ("// mine\n")
	s.frame()
	gate := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(open)
	g.mu.Lock()
	g.gate = gate // every read hangs from now: the discard's reload among them
	g.mu.Unlock()
	if w.MayClose() {
		t.Fatal("premise: the quit went ahead over unsaved text")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	if w.CloseModalOpen() {
		t.Fatalf("Discard all left the prompt open: %q", w.ModalText())
	}
	g.mu.Lock()
	g.gate = nil
	g.mu.Unlock()
	open()
	d := w.DocumentOf("a.go")
	s.until("the reload ended", func() bool { return d.CloseState().Flight == view.FlightNone })
	for range 3 {
		s.frame()
	}
	if got := d.Buf.Snapshot().Text().String(); !strings.HasPrefix(got, "// mine\n") {
		t.Fatalf("the cancelled discard completed later: the text is gone (%q)", got)
	}
	if cs := d.CloseState(); cs.Kept != view.KeptUnsaved {
		t.Errorf("after Cancel the text is not the person's unsaved text: %+v", cs)
	}
}

// Review N6: a close's forced drop (Discard all over a hung save) holds
// only while that close goes on: a quit that cannot go on (no Quit here)
// leaves nothing dropped for it, so the document, shown again, is the
// person's like any other. Restated for the close model (2026-12-10): the
// save is stopped, the text stays and is unsaved.
func TestR97ForcedDropEndsWithItsClose(t *testing.T) {
	var entered chan struct{}
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(c *Config) {
		c.Quit = nil
		c.SaveWait = 50 * time.Millisecond
		c.Store, entered, _ = blockStore(t, c.Store.(*memStore), "a.go", false) // released only at cleanup
	})
	s.settle()
	s.typ("x")
	s.frame()
	w.DocumentOf("a.go").Save(false)
	waitCh(t, entered, "the save reached the store")
	if w.MayClose() {
		t.Fatal("closed over a hung save")
	}
	for range 3 {
		s.frame()
	}
	if !w.CloseModalOpen() {
		t.Fatal("premise: no modal behind the hung save")
	}
	w.TestAnswerCloseModal(ChooseDiscardAll)
	d := w.DocumentOf("a.go")
	s.until("nothing dropped for a quit that cannot go on", func() bool {
		return len(w.quitDrops) == 0 && d.CloseState().Kept == view.KeptUnsaved && strings.HasPrefix(d.Buf.Snapshot().Text().String(), "x")
	})
}

// R106, path 3's wording: a file made clean by no save of the person's
// (here another program writes exactly the buffer's text) is never
// reported as saved: Save all says FileAlreadyClean, writes nothing, and
// claims nothing. A save of the person's that lands is still FileSaved.
func TestSaveDocsAlreadyCleanIsNotSaved(t *testing.T) {
	w, m, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", nil)
	s.settle()
	s.typ("x")
	s.frame()
	d := w.DocumentOf("a.go")
	if !d.Modified() {
		t.Fatal("premise: the typing is not unsaved")
	}
	text := d.Buf.Snapshot().Text().String()
	m.set(memRoot+"/a.go", text) // another program writes exactly the buffer's text
	d.CheckDisk()
	s.until("clean by content", func() bool { return !d.Modified() && !d.Busy() })
	n := m.n
	res := w.SaveDocs(context.Background(), []*view.Document{d})
	if len(res) != 1 || res[0].Outcome != FileAlreadyClean || res[0].Outcome.String() != "already clean" {
		t.Fatalf("Save all over a file made clean by another's write: %+v, want already clean", res)
	}
	if m.n != n {
		t.Error("Save all wrote a file that already held the text")
	}

	s.typ("y")
	s.frame()
	if res := w.SaveDocs(context.Background(), []*view.Document{d}); len(res) != 1 || res[0].Outcome != FileSaved {
		t.Fatalf("Save all of the person's text: %+v, want saved", res)
	}
}
