package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// The reopen of a removed folder (R109 amendment, the front's limits of
// 2026-12-03) and the one answer that writes over a file that exists.

// reopenTab: dir/a.go ("one\ntwo\n") open, "MINE " typed at its start, its
// folder then removed and made again with a.go holding theirs (a branch
// switch and back). No look has run since.
func reopenTab(t *testing.T, theirs string) (d *Document, top, dir, p string, old wbase) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p = filepath.Join(dir, "a.go")
	writeAside(t, p, "one\ntwo\n")
	d, _ = slOpen(t, p)
	r39Type(t, d, "one", "MINE ")
	d.mu.Lock()
	old = d.base
	d.mu.Unlock()
	if !old.ok {
		t.Fatal("premise: the tab has a base")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, theirs)
	return d, top, dir, p, old
}

func reopenBase(d *Document) (wbase, bool, overQ) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.base, d.reopened, d.awayFile
}

func reopenSave(d *Document) (asked bool, why string) {
	d.Save(false)
	d.WaitSave()
	_, why = d.Status()
	return zzAsking(d), why
}

// The control: a reopen merge with no clash commits theirs, and base
// moves with it; the save writes without asking.
func TestRuleWReopenMergeWithNoClashMovesBase(t *testing.T) {
	d, _, _, p, old := reopenTab(t, "one\nTWO\n")
	reopenLook(t, d, true)
	r39Until(t, d, "theirs merged", func() bool { return r39Text(d) == "MINE one\nTWO\n" })
	b, _, _ := reopenBase(d)
	if !b.ok || sameBase(b, old) {
		t.Fatalf("base did not move to the recreated file: %+v", b)
	}
	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\nTWO\n" {
		t.Fatalf("the save after a clean reopen merge: asked %v %q, file %q", asked, why, readFile(t, p))
	}
}

// Limit 1: a merge aborted by typing (every try collides with a
// keystroke) commits nothing and moves nothing; the save asks.
func TestRuleWReopenAbortedMergeMovesNoBase(t *testing.T) {
	d, _, _, p, old := reopenTab(t, "one\nTWO\n")
	var typing atomic.Bool
	typing.Store(true)
	mergeBeforeCommit = func(hd *Document) {
		if hd == d && typing.Load() {
			r3type(d, 0, "x")
		}
	}
	t.Cleanup(func() { mergeBeforeCommit = nil })
	reopenLook(t, d, true)
	if strings.Contains(r39Text(d), "TWO") {
		t.Fatalf("premise: the merge was aborted, theirs not brought in: %q", r39Text(d))
	}
	if b, _, _ := reopenBase(d); !sameBase(b, old) {
		t.Fatalf("an aborted reopen merge moved base: %+v (was %+v)", b, old)
	}
	if asked, why := reopenSave(d); !asked || readFile(t, p) != "one\nTWO\n" {
		t.Fatalf("the save after an aborted merge: asked %v %q, file %q", asked, why, readFile(t, p))
	}
	typing.Store(false)
}

// Limit 2: a link anywhere in the path (here the folder made again is a
// link to a folder elsewhere): no reopen; the save asks and writes
// nothing, and so does its answer.
func TestRuleWReopenNeverThroughALinkInThePath(t *testing.T) {
	d, top, dir, p, old := reopenTab(t, "x\n")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	away := filepath.Join(top, "elsewhere")
	if err := os.Mkdir(away, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, filepath.Join(away, "a.go"), "one\nTWO\n")
	if err := os.Symlink(away, dir); err != nil {
		t.Fatal(err)
	}
	reopenLook(t, d, false)
	if b, re, _ := reopenBase(d); re || !sameBase(b, old) || strings.Contains(r39Text(d), "TWO") {
		t.Fatalf("a look reopened through a link: reopened %v base %+v text %q", re, b, r39Text(d))
	}
	for i := range 2 {
		if asked, why := reopenSave(d); !asked || readFile(t, p) != "one\nTWO\n" {
			t.Fatalf("cmd-S #%d through a link: asked %v %q, file %q", i+1, asked, why, readFile(t, p))
		}
	}
	if fi, err := os.Lstat(dir); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v %v", fi, err)
	}
}

// Limit 3: a renamed folder is not a removed one: no reopen, even with a
// folder of the same name made in its place; the save asks, its answer
// asks again, and neither file changes.
func TestRuleWReopenNeverForARenamedFolder(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "one\ntwo\n")
	d, _ := slOpen(t, p)
	r39Type(t, d, "one", "MINE ")
	if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "one\nTWO\n")
	reopenLook(t, d, false)
	if _, re, _ := reopenBase(d); re || strings.Contains(r39Text(d), "TWO") {
		t.Fatalf("a look reopened a renamed folder's path: text %q", r39Text(d))
	}
	for i := range 2 {
		if asked, why := reopenSave(d); !asked || readFile(t, p) != "one\nTWO\n" || readFile(t, filepath.Join(top, "dir2", "a.go")) != "one\ntwo\n" {
			t.Fatalf("cmd-S #%d after a rename: asked %v %q", i+1, asked, why)
		}
	}
}

// clashAsked: the question of a tab whose reopened file clashed.
func clashAsked(why string) bool { return strings.Contains(why, "came back in a new folder") }

// reopenClash: a reopen merge with a clash (theirs changed the line the
// person typed on) commits nothing: no text, no base; cmd-S asks with
// Overwrite, Reload, Save As (never "Save again"), records the file
// identity on the question, and writes nothing.
func reopenClash(t *testing.T) (d *Document, top, p string, rec overQ) {
	t.Helper()
	d, top, _, p, old := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if b, _, _ := reopenBase(d); !sameBase(b, old) || strings.Contains(r39Text(d), "ONE") {
		t.Fatalf("a clashing reopen merge committed: base %+v text %q", b, r39Text(d))
	}
	asked, why := reopenSave(d)
	if !asked || readFile(t, p) != "ONE\ntwo\n" || !clashAsked(why) || !strings.Contains(why, "Overwrite") || !strings.Contains(why, "Reload") || !strings.Contains(why, "Save As") || strings.Contains(why, "Save again") {
		t.Fatalf("cmd-S after a clash: asked %v %q, file %q", asked, why, readFile(t, p))
	}
	_, _, rec = reopenBase(d)
	return d, top, p, rec
}

// A clash: cmd-S #1 asks with Overwrite; answering Overwrite replaces the
// file with the buffer, moves base, and leaves the document clean.
func TestRuleWReopenClashAsksThenOverwriteWrites(t *testing.T) {
	d, _, p, rec := reopenClash(t)
	if rec.q == 0 || !rec.id.Exists || !rec.id.Hashed {
		t.Fatalf("premise: clash question recorded no identity: %+v", rec)
	}
	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\ntwo\n" || d.Modified() {
		t.Fatalf("Overwrite answer: asked %v %q, file %q, modified %v", asked, why, readFile(t, p), d.Modified())
	}
}

// Between question and answer a file with the same bytes is renamed into
// place (option B, 2026-12-04): Overwrite accepts the matching Entry+Hash
// and writes the buffer, keeping the swapped-in file's mode.
func TestRuleWReopenClashSameBytesSwapOverwritesAndKeepsMode(t *testing.T) {
	d, top, p, _ := reopenClash(t)
	tmp := filepath.Join(top, "swap.tmp")
	writeAside(t, tmp, "ONE\ntwo\n")
	if err := os.Chmod(tmp, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\ntwo\n" {
		t.Fatalf("Overwrite over same-bytes swapped file: asked %v %q, file %q", asked, why, readFile(t, p))
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o640 {
		t.Fatalf("swapped-in file's mode = %04o, want 0640", fi.Mode().Perm())
	}
}

// Between question and answer the content changes in place: the answer
// asks again and writes nothing.
func TestRuleWReopenClashChangedContentAsksAgain(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	writeAside(t, p, "ONE\ntwo\nthree\n")
	if asked, why := reopenSave(d); !asked || readFile(t, p) != "ONE\ntwo\nthree\n" {
		t.Fatalf("the answer over changed content: asked %v %q, file %q", asked, why, readFile(t, p))
	}
}

// reopenLook is a look and the merge it offers (the editor's next frame
// starts it), both ended; must: the merge is offered.
func reopenLook(t *testing.T, d *Document, must bool) {
	t.Helper()
	<-zzLook(d)
	d.WaitSave()
	if !d.MergeDisk(Agent) {
		if must {
			st, why := d.Status()
			t.Fatalf("premise: the look offers a merge: %v %q", st, why)
		}
		return
	}
	d.WaitSave()
}

// The save asks before any look (the folder removed); a look then does
// not reopen under that armed question (a merge would hide it, or refuse
// the answer queued behind it: the ui's SaveAtOnce under load): the
// question stays shown, and the answer asks again, no bytes (restated: it
// wrote over the file under the dropped exception).
func TestRuleWReopenLookAfterTheQuestionKeepsItShown(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
	if asked, why := reopenSave(d); !asked {
		t.Fatalf("premise: cmd-S asks: %q", why)
	}
	reopenLook(t, d, false)
	if _, re, _ := reopenBase(d); re || !zzAsking(d) {
		st, why := d.Status()
		t.Fatalf("a look under the armed question reopened (%v) or hid it: %v %q", re, st, why)
	}
	if asked, why := reopenSave(d); !asked || readFile(t, p) != "ONE\ntwo\n" {
		t.Fatalf("the answer: asked %v %q, file %q", asked, why, readFile(t, p))
	}
}

// A look that finds the folder made again but no file in it yet (a
// checkout between its mkdir and its write) does not reopen, and drops no
// base; once the file is written, the next look reopens and merges it, and
// the save writes without asking (no clash).
func TestRuleWReopenWaitsForTheFile(t *testing.T) {
	d, _, _, p, old := reopenTab(t, "x\n")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	reopenLook(t, d, false)
	if b, re, _ := reopenBase(d); re || !sameBase(b, old) {
		t.Fatalf("a look reopened a folder with no file yet: reopened %v base %+v", re, b)
	}
	writeAside(t, p, "one\nTWO\n")
	reopenLook(t, d, true)
	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\nTWO\n" {
		t.Fatalf("after the file came: asked %v %q, file %q", asked, why, readFile(t, p))
	}
}

// The folder made again stays empty: the save asks (folder removed), and
// its answer creates the file.
func TestRuleWReopenEmptyFolderAnswerCreates(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "x\n")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if asked, why := reopenSave(d); !asked {
		t.Fatalf("premise: asked: %q", why)
	}
	if asked, why := reopenSave(d); asked || readFile(t, p) != r39Text(d) {
		t.Fatalf("the answer: asked %v %q", asked, why)
	}
}

// A look while the folder is gone raises the folder-removed question
// (shown, not armed); the folder comes back with a file, and the next look
// reopens it: that question ends, so the person's cmd-S is not its answer
// (an exclusive create refused by the file there). The save asks about
// the clash; no answer writes.
func TestRuleWReopenEndsTheStaleFolderQuestion(t *testing.T) {
	d, _, dir, p, _ := reopenTab(t, "ONE\ntwo\n")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	<-zzLook(d)
	d.WaitSave()
	if !zzAsking(d) {
		st, why := d.Status()
		t.Fatalf("premise: the look asks about the removed folder: %v %q", st, why)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "ONE\ntwo\n")
	// the person's cmd-S lands while the reopen's merge runs (queued)
	var once atomic.Bool
	st := d.Store.(*srStore)
	st.mu.Lock()
	st.onBeforeRd = func(context.Context, string) {
		if d.Busy() && once.CompareAndSwap(false, true) { // the merge's read, in its flight
			d.Save(false)
		}
	}
	st.mu.Unlock()
	reopenLook(t, d, true)
	d.WaitSave()
	if !once.Load() {
		t.Fatal("premise: a cmd-S was queued under the merge")
	}
	_, why := d.Status()
	if !zzAsking(d) || readFile(t, p) != "ONE\ntwo\n" {
		t.Fatalf("cmd-S during the reopen merge: asked %v %q, file %q", zzAsking(d), why, readFile(t, p))
	}
	// asked about the clash (not the stale folder question): cmd-S #1 arms
	// Overwrite (no bytes), cmd-S #2 overwrites the clashing file (option B).
	if asked, why := reopenSave(d); !asked || !clashAsked(why) || !strings.Contains(why, "Overwrite") || readFile(t, p) != "ONE\ntwo\n" {
		t.Fatalf("cmd-S #1 after the reopen: asked %v %q, file %q", asked, why, readFile(t, p))
	}
	if asked, why := reopenSave(d); asked || readFile(t, p) != "MINE one\ntwo\n" {
		t.Fatalf("cmd-S #2 (Overwrite) after the reopen: asked %v %q, file %q", asked, why, readFile(t, p))
	}
}
