package embed

// Review of h2-state (rev-h2-state): failing tests only.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/ui"
)

// BIG. Promise 5: waking is New with the same Options. A host that
// switches sessions Sleeps the old editor and makes a New one at once
// (Sleep returned nil: the editor is asleep). Sleep returns before
// Close's work ends, and the lock is released only at its end, so the
// woken editor finds the state locked: it reopens no tabs and keeps
// nothing (its comments go to a memory Book).
func TestZZRevH2SleepThenNewAtOnce(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.open("c.go", Lines{From: 30, To: 30})
	r.settle()
	if err := r.ed.Sleep(); err != nil {
		t.Fatal(err)
	}
	r2 := newRig(t, Options{Root: root, StateDir: dir}) // at once, as a session switch does
	if r2.ed.state == nil {
		t.Fatalf("woken right after Sleep returned: memory only, note %q", r2.ed.State().Note)
	}
	if after := r2.reopened(); !slices.Equal(tabPaths(after), []string{"a.go", "c.go"}) {
		t.Fatalf("woke to %v", tabPaths(after))
	}
}

// BIG. Promise 5: Sleep never saves or discards edits on its own; promise
// 3: comments are the person's words. An editor whose state is memory
// only (the second on a StateDir, which "keeps nothing", or no StateDir)
// holds a draft comment. Sleep checks only unsaved file edits: it closes,
// and the draft is gone (Err says ErrUnsent after the fact; nothing woken
// has it).
func TestZZRevH2SleepDropsMemoryOnlyDrafts(t *testing.T) {
	for _, name := range []string{"second on a StateDir", "no StateDir"} {
		t.Run(name, func(t *testing.T) {
			root, dir := stateRoot(t)
			var first *rig
			o := Options{Root: root}
			if name == "second on a StateDir" {
				o.StateDir = dir
				first = newRig(t, o)
				first.open("b.go", Lines{})
			}
			r := newRig(t, o)
			r.comment("a.go", Lines{From: 3, To: 3}, "my words")
			err := r.ed.Sleep()
			if err == nil {
				<-r.ed.Done()
				t.Fatalf("Sleep closed an editor holding a draft only in memory: Err %v", r.ed.Err())
			}
			if r.ed.isClosed() {
				t.Fatal("refused Sleep closed the editor")
			}
		})
	}
}

// SMALL (pre-existing in Open). The brief: a crafted session must never
// open a file outside Root (R73.3: real path inside the real root). A
// name in session.json that goes through a symlink to outside Root is
// reopened as a tab; a host's Open of the same name opens it too.
func TestZZRevH2SessionSymlinkOutOfRoot(t *testing.T) {
	root, dir := stateRoot(t)
	outside := t.TempDir()
	writeFile(t, outside, "secret.go", "package secret\n\nvar Key = 1\n")
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.go"), filepath.Join(root, "s.go")); err != nil {
		t.Fatal(err)
	}
	putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "a.go"}, {Path: "out/secret.go", Line: 2}, {Path: "s.go"}}, Active: 0})
	r := newRig(t, Options{Root: root, StateDir: dir})
	after := r.reopened()
	r.settle()
	for _, p := range tabPaths(after) {
		if p != "a.go" {
			t.Errorf("reopened %s, whose real path is outside Root %s", p, root)
		}
	}
	// what a host's Open of the same names does, for comparison
	for _, p := range []string{"out/secret.go", "s.go"} {
		n := len(r.h.seen(EvOpened))
		err := r.ed.Open(p, Lines{})
		time.Sleep(300 * time.Millisecond)
		t.Logf("host Open(%s): %v, opened %v, failed %d", p, err, len(r.h.seen(EvOpened)) > n, len(r.h.seen(EvOpenFailed)))
	}
}

// session.json a symlink to a file elsewhere: not read, and never written
// through.
func TestZZRevH2SessionFileSymlink(t *testing.T) {
	root, dir := stateRoot(t)
	os.MkdirAll(dir, 0o700)
	elsewhere := filepath.Join(t.TempDir(), "precious.txt")
	os.WriteFile(elsewhere, []byte(`{"version":1,"sides":[{"tabs":[{"path":"b.go"}],"active":0}]}`), 0o600)
	before, _ := os.ReadFile(elsewhere)
	os.Symlink(elsewhere, filepath.Join(dir, "session.json"))
	r := newRig(t, Options{Root: root, StateDir: dir})
	after := r.reopened()
	if len(after.Tabs) > 0 {
		t.Fatalf("read through the symlink: %v", tabPaths(after))
	}
	r.open("a.go", Lines{})
	r.closeNow()
	if got, _ := os.ReadFile(elsewhere); string(got) != string(before) {
		t.Fatalf("wrote through the symlink: %q", got)
	}
}

// Promise 3 then a round trip: a journal with a torn tail and a bad middle
// record; the person adds a draft, closes, reopens: every draft once.
func TestZZRevH2JournalDamagedThenRoundTrip(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.comment("a.go", Lines{From: 3, To: 3}, "one")
	r.comment("a.go", Lines{From: 4, To: 4}, "two")
	r.comment("b.go", Lines{From: 3, To: 3}, "three")
	r.closeNow()
	js, _ := filepath.Glob(filepath.Join(dir, "comments", "*", "comments.jsonl"))
	if len(js) != 1 {
		t.Fatalf("journals %v", js)
	}
	data, _ := os.ReadFile(js[0])
	recs := strings.SplitAfter(string(data), "\n")
	mid := len(recs) / 2
	bad := strings.Join(recs[:mid], "") + "\x00garbage\n" + strings.Join(recs[mid:], "") + `{"v":1,"ev":"comm`
	os.WriteFile(js[0], []byte(bad), 0o600)

	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.state("three drafts", func(s State) bool { return s.Drafts == 3 })
	r2.comment("a.go", Lines{From: 5, To: 5}, "four")
	r2.closeNow()
	for i := range 2 {
		r3 := newRig(t, Options{Root: root, StateDir: dir})
		r3.settle()
		time.Sleep(200 * time.Millisecond)
		if s := r3.ed.State(); s.Drafts != 4 || s.Comments != 4 {
			t.Fatalf("reopen %d: drafts %d comments %d, want 4 (note %q)", i, s.Drafts, s.Comments, s.Note)
		}
		r3.closeNow()
	}
}

// Promise 3: a journal holding one record of a newer format still keeps
// (and shows) every draft it can read.
func TestZZRevH2JournalNewerRecord(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.comment("a.go", Lines{From: 3, To: 3}, "one")
	r.comment("b.go", Lines{From: 3, To: 3}, "two")
	r.closeNow()
	js, _ := filepath.Glob(filepath.Join(dir, "comments", "*", "comments.jsonl"))
	data, _ := os.ReadFile(js[0])
	os.WriteFile(js[0], append(data, []byte("{\"v\":99,\"ev\":\"future\",\"x\":1}\n")...), 0o600)
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.settle()
	time.Sleep(200 * time.Millisecond)
	s := r2.ed.State()
	if s.Drafts != 2 {
		t.Fatalf("drafts %d, want 2 (note %q, kept book %v)", s.Drafts, s.Note, r2.ed.keptBook)
	}
	if s.Note == "" {
		t.Fatal("no line about the record not read")
	}
}

// Marks moved aside, then nothing changed and closed, twice: every
// damaged copy kept, none overwritten, the next start clean.
func TestZZRevH2MarksAsideTwice(t *testing.T) {
	root, dir := stateRoot(t)
	os.MkdirAll(dir, 0o700)
	p := filepath.Join(dir, "marks.json")
	os.WriteFile(p, []byte("first damage"), 0o600)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.closeNow()
	os.WriteFile(p, []byte("second damage"), 0o600)
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.closeNow()
	aside, _ := filepath.Glob(p + ".unread-*")
	var got []string
	for _, a := range aside {
		b, _ := os.ReadFile(a)
		got = append(got, string(b))
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"first damage", "second damage"}) {
		t.Fatalf("aside %v", got)
	}
	r3 := newRig(t, Options{Root: root, StateDir: dir})
	if n := r3.ed.State().Note; n != "" {
		t.Fatalf("third start: %q", n)
	}
}

// A tab whose file became a directory: not reopened, one line, the rest
// reopen.
func TestZZRevH2FileBecameDirectory(t *testing.T) {
	root, dir := stateRoot(t)
	os.MkdirAll(filepath.Join(root, "d.go", "x"), 0o755)
	putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "d.go"}, {Path: "a.go", Line: 2}}, Active: 0})
	r := newRig(t, Options{Root: root, StateDir: dir})
	after := r.reopened()
	if !slices.Equal(tabPaths(after), []string{"a.go"}) {
		t.Fatalf("tabs %v", tabPaths(after))
	}
	if n := r.state("the note", func(s State) bool { return s.Note != "" }).Note; !strings.Contains(n, "d.go") {
		t.Fatalf("note %q", n)
	}
}

// SMALL. A tab not reopened (gone) keeps its reserved place for good: the
// file made again later and opened by the person lands before the tabs
// opened before it, not at the end.
func TestZZRevH2GoneTabKeepsItsPlace(t *testing.T) {
	root, dir := stateRoot(t)
	putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "gone.go"}, {Path: "a.go"}}, Active: 1})
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.reopened()
	r.open("b.go", Lines{})
	writeFile(t, root, "gone.go", "package a\n")
	r.open("gone.go", Lines{})
	r.settle()
	if got := tabPaths(r.tabs()); !slices.Equal(got, []string{"a.go", "b.go", "gone.go"}) {
		t.Fatalf("tabs %v: the newest open is not last", got)
	}
}

// The host still learns of drafts kept in StateDir before Sleep (State),
// and Err stays nil: a check of what the builder reports.
func TestZZRevH2KeptDraftsVisibleToHost(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.comment("a.go", Lines{From: 3, To: 3}, "kept")
	if r.ed.State().Drafts != 1 {
		t.Fatal("no draft in State")
	}
	if err := r.ed.Sleep(); err != nil {
		t.Fatal(err)
	}
	<-r.ed.Done()
	if err := r.ed.Err(); errors.Is(err, ErrUnsent) {
		t.Fatalf("Err %v", err)
	}
}

// BIG. Promise 1: the same tabs in the same order. The person closes a tab put
// back and opens it again (it is now last in the strip); the next start
// must show the strip as it was, not the order read at New.
func TestZZRevH2ReopenedTabClosedAndOpenedAgain(t *testing.T) {
	root, dir := stateRoot(t)
	putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "a.go"}, {Path: "b.go"}, {Path: "c.go"}}, Active: 0})
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.reopened()
	r.open("a.go", Lines{})
	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go closed", func() bool { return !slices.Contains(tabPaths(r.tabs()), "a.go") })
	r.open("a.go", Lines{})
	r.settle()
	before := tabPaths(r.tabs())
	if !slices.Equal(before, []string{"b.go", "c.go", "a.go"}) {
		t.Fatalf("strip %v", before)
	}
	r.closeNow()
	if got := tabPaths(sessionOf(t, dir)); !slices.Equal(got, before) {
		t.Fatalf("saved %v, the strip was %v", got, before)
	}
}

// Promise 1: sent comments come back too (the default Book).
func TestZZRevH2SentCommentsKept(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.comment("a.go", Lines{From: 3, To: 3}, "sent one")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	r.state("sent", func(s State) bool { return s.Sent == 1 })
	r.comment("a.go", Lines{From: 4, To: 4}, "draft one")
	r.closeNow()
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.state("one sent, one draft", func(s State) bool { return s.Sent == 1 && s.Drafts == 1 })
}

// Sleep while a Deliver is in flight: nothing sent is lost; waking shows
// the batch (sent or uncertain), never as gone.
func TestZZRevH2SleepDuringDeliver(t *testing.T) {
	root, dir := stateRoot(t)
	release := make(chan struct{})
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.h.answer = func(int, Batch) (Reach, error) { <-release; return HandedOver, nil }
	r.comment("a.go", Lines{From: 3, To: 3}, "in flight")
	r.ed.Send()
	waitFor(t, "the deliver called", func() bool { return len(r.h.delivered()) == 1 })
	err := r.ed.Sleep()
	t.Logf("Sleep during Deliver: %v", err)
	time.AfterFunc(300*time.Millisecond, func() { close(release) })
	if err == nil {
		<-r.ed.Done()
	} else {
		r.closeNow()
	}
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	s := r2.state("the batch", func(s State) bool { return s.Comments == 1 })
	t.Logf("woke: %+v", s.Last)
}

// A file changed since, whose caret line is not UTF-8 (a Latin-1 file):
// the caret's line is found again after lines inserted above.
func TestZZRevH2ChangedNonUTF8Line(t *testing.T) {
	root, dir := stateRoot(t)
	body := strings.Repeat("plain\n", 10) + "caf\xe9 au lait\n" + strings.Repeat("plain\n", 10)
	writeFile(t, root, "l.txt", body)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("l.txt", Lines{From: 11, To: 11})
	r.settle()
	if l := r.tab("l.txt").Line; l != 10 {
		t.Fatalf("caret %d", l)
	}
	r.closeNow()
	writeFile(t, root, "l.txt", "new\nnew\nnew\n"+body)
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.reopened()
	if l := r2.tab("l.txt").Line; l != 13 {
		t.Fatalf("caret on line %d, the line moved to 13", l)
	}
}

// A host's Open of a file not kept, right after New: shown, after the
// kept tabs, which keep their order and the keyboard is the host's.
func TestZZRevH2HostOpenOtherFileRightAfterNew(t *testing.T) {
	root, dir := stateRoot(t)
	writeFile(t, root, "d.go", lines(20, "var d%d = 0"))
	for range 5 {
		putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "a.go", Line: 3}, {Path: "c.go", Line: 100, Top: 90, Text: "var c101 = 0"}, {Path: "b.go", Line: 1}}, Active: 1})
		r := newRig(t, Options{Root: root, StateDir: dir})
		if err := r.ed.Open("d.go", Lines{From: 5, To: 5}); err != nil {
			t.Fatal(err)
		}
		r.saw(EvOpened)
		after := r.reopened()
		if r.shown() != "d.go" || !slices.Equal(tabPaths(after), []string{"a.go", "c.go", "b.go", "d.go"}) {
			t.Fatalf("shown %s tabs %v", r.shown(), tabPaths(after))
		}
		if r.tab("d.go").Line != 4 || r.tab("c.go").Line != 100 {
			t.Fatalf("d.go %+v c.go %+v", r.tab("d.go"), r.tab("c.go"))
		}
		r.closeNow()
	}
}

// BIG (no words lost). Promise 5: Sleep never saves on its own. A key
// already applied on the UI goroutine (typeText returned) but not yet
// observed (the next frame's OnChange): Sleep reads the last observed
// list, finds nothing, closes, and Close's save writes the edit. The
// window is until the next frame: a letter then the host's session-switch
// key in one event batch. Wider than the DECISIONS doubt ("an edit still
// being made").
func TestZZRevH2SleepRightAfterTyping(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("b.go", Lines{From: 1, To: 1})
	r.typeOK("Z")
	err := r.ed.Sleep()
	if err == nil {
		<-r.ed.Done()
		if disk, _ := os.ReadFile(filepath.Join(root, "b.go")); strings.Contains(string(disk), "Z") {
			t.Fatal("Sleep saved an edit on its own")
		}
	}
}
