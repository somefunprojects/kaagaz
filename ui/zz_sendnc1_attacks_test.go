package ui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

type sendnc1Env struct {
	l    *Loop
	s    *surface
	p    *g84Port
	root string
}

func newSendnc1Env(t *testing.T) *sendnc1Env {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a.txt": "alpha\nbeta\n", "b.txt": "one\ntwo\n", "c.txt": "three\nfour\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := &g84Port{root: root}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a.txt", Font: testFont(), Port: p, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	return &sendnc1Env{l: l, s: s, p: p, root: root}
}

func (x *sendnc1Env) edit(t *testing.T, name string) *view.Document {
	t.Helper()
	if err := x.l.W.Open(x.s.h, name, nil); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	d := x.l.W.DocumentOf(name)
	hyd2EditBuf(t, d.Buf, 0, 0, "mine ")
	x.s.settle()
	if !d.Modified() {
		t.Fatalf("premise: %s not modified", name)
	}
	return d
}

func (x *sendnc1Env) comment(t *testing.T, name, quote, body string) comments.ID {
	t.Helper()
	d := x.l.W.DocumentOf(name)
	snap := d.Buf.Snapshot()
	at := strings.Index(snap.Text().String(), quote)
	if at < 0 {
		t.Fatalf("premise: %q not in %s", quote, name)
	}
	v, err := x.l.Book.Add(name, comments.Selection{Rev: uint64(snap.Rev()), Start: at, End: at + len(quote)}, body, comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	return v.ID
}

func (x *sendnc1Env) asked(t *testing.T, d *view.Document, want string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !d.DiskConflict(); {
		if time.Now().After(end) {
			t.Fatalf("premise: %s never asked about", d.Path)
		}
		x.s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	x.s.settle()
	if _, why := d.Status(); why != want {
		t.Fatalf("premise: %s's question is %q, want %q", d.Path, why, want)
	}
}

func (x *sendnc1Env) gone(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(x.root, name)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is on disk again (stat err %v): strip %q", name, err, x.l.W.Message())
	}
}

func (x *sendnc1Env) drafted(id comments.ID) bool {
	return slices.ContainsFunc(x.l.Book.Draft(), func(d comments.DraftItem) bool { return d.ID == id })
}

// Finding 1 (BIG): a refused file replaced with non-text (invalid UTF-8) whose
// lossy U+FFFD decoding matches the buffer's text STILL sends its comment to
// the agent as Current (with item, text, and file ref).
//
// view.isText rejects invalid UTF-8 (nb.Snapshot().ReadOnly()), so b.txt gets
// a standing question ("replaced with non-text content") and SaveNoConflict
// refuses to save it. ui/sealcheck.go's diskText calls buffer.Open without
// checking ReadOnly(), decoding invalid byte 0xff to U+FFFD; check() sees
// s.Text().String() == text and never checks r.doc.DiskConflict(). bookSink's
// AtSend also ignores ReadOnly(). Result: the strip says b.txt was not saved,
// b.txt on disk remains invalid UTF-8, yet the agent receives b.txt's comment
// as Current.
func TestZZSendnc1NonTextMatchingDecodedTextSendsComment(t *testing.T) {
	x := newSendnc1Env(t)
	bPath := filepath.Join(x.root, "b.txt")
	if err := os.WriteFile(bPath, []byte("one\n\uFFFD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bd := x.edit(t, "b.txt") // buffer is now "mine one\n\uFFFD\n" (valid UTF-8)
	x.comment(t, "a.txt", "alpha", "on a")
	inB := x.comment(t, "b.txt", "mine one", "on b")

	bad := []byte("mine one\n\xff\n") // invalid UTF-8, decodes to "mine one\n\uFFFD\n"
	if err := os.WriteFile(bPath, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	x.asked(t, bd, "replaced with non-text content")

	x.l.W.Run(x.s.h, CmdSend)
	x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
	x.s.settle()

	if got, err := os.ReadFile(bPath); err != nil || string(got) != string(bad) {
		t.Fatalf("premise: b.txt changed on disk: %q, %v", got, err)
	}
	pr := x.p.prompts()[0]
	if len(pr.Items) != 1 || pr.Items[0].Path != "a.txt" {
		t.Errorf("agent received comment(s) from refused non-text file b.txt: %+v; strip %q", pr.Items, x.l.W.Message())
	}
	if strings.Contains(pr.Text, "b.txt") || strings.Contains(pr.Compact, "b.txt") {
		t.Errorf("prompt mentions refused non-text file b.txt: %q", pr.Text)
	}
	for _, f := range pr.Files {
		if strings.Contains(f.Path, "b.txt") {
			t.Errorf("prompt hands agent a FileRef for refused non-text file b.txt: %+v", pr.Files)
		}
	}
	if !x.drafted(inB) {
		t.Errorf("comment on refused non-text file b.txt did not stay a draft; strip %q", x.l.W.Message())
	}
}

// Finding 2 (BIG): a refused file with an R109 away DiskConflict (parent folder
// moved and recreated with matching text at the path) STILL sends its comment
// to the agent through sealcheck.
//
// SaveNoConflict refuses because bd.DiskConflict() is true (away), so sub/b.txt
// is recorded in sendRefused and not saved. diskText reads sub/b.txt by path,
// finds the same text as the buffer, and check() skips r.doc.DiskConflict()
// when s.Text().String() == text.
func TestZZSendnc1AwayConflictMatchingPathSendsComment(t *testing.T) {
	x := newSendnc1Env(t)
	sub := filepath.Join(x.root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	bPath := filepath.Join(sub, "b.txt")
	if err := os.WriteFile(bPath, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bd := x.edit(t, "sub/b.txt") // buffer is "mine one\ntwo\n"
	x.comment(t, "a.txt", "alpha", "on a")
	inB := x.comment(t, "sub/b.txt", "two", "on b")

	// Move sub away and recreate sub/b.txt with the same text as the buffer.
	if err := os.Rename(sub, filepath.Join(x.root, "sub.old")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bPath, []byte("mine one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bd.CheckDisk()
	for end := time.Now().Add(5 * time.Second); !bd.DiskConflict(); {
		if time.Now().After(end) {
			t.Fatal("premise: sub/b.txt never raised away DiskConflict")
		}
		x.s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	x.s.settle()

	x.l.W.Run(x.s.h, CmdSend)
	x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
	x.s.settle()

	pr := x.p.prompts()[0]
	if len(pr.Items) != 1 || pr.Items[0].Path != "a.txt" {
		t.Errorf("agent received comment(s) from refused away-conflict file sub/b.txt: %+v; strip %q", pr.Items, x.l.W.Message())
	}
	if !x.drafted(inB) {
		t.Errorf("comment on refused away-conflict file sub/b.txt did not stay a draft; strip %q", x.l.W.Message())
	}
}

// Finding 3 (SMALL): when a file's standing question is discovered by
// SaveNoConflict's own save (watcher lag, or during binary settleCut while
// ext.pending is true), SaveNoConflict returns true so send() omits it from
// sendRefused. The strip then misses the refused file (and with a second
// already-refused file, drops it completely from the strip).
func TestZZSendnc1ConflictDiscoveredDuringSendMissedInStrip(t *testing.T) {
	t.Run("deleted_before_watcher_with_second_refused_file", func(t *testing.T) {
		x := newSendnc1Env(t)
		bd := x.edit(t, "b.txt")
		cd := x.edit(t, "c.txt")
		x.comment(t, "a.txt", "alpha", "on a")

		// c.txt is already asked ("deleted").
		if err := os.Remove(filepath.Join(x.root, "c.txt")); err != nil {
			t.Fatal(err)
		}
		x.asked(t, cd, "deleted")

		// b.txt is deleted right before send, before watcher notices.
		if err := os.Remove(filepath.Join(x.root, "b.txt")); err != nil {
			t.Fatal(err)
		}
		if bd.DiskConflict() {
			t.Fatal("premise: watcher fired before CmdSend")
		}

		x.l.W.Run(x.s.h, CmdSend)
		x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
		x.s.settle()

		x.gone(t, "b.txt")
		x.gone(t, "c.txt")
		if !bd.DiskConflict() {
			t.Fatalf("premise: b.txt should have DiskConflict after refused save")
		}
		msg := x.l.W.Message()
		for _, want := range []string{"b.txt not saved: deleted on disk", "c.txt not saved: deleted on disk"} {
			if !strings.Contains(msg, want) {
				t.Errorf("strip %q lacks %q", msg, want)
			}
		}
	})

	t.Run("binary_during_settleCut", func(t *testing.T) {
		x := newSendnc1Env(t)
		bd := x.edit(t, "b.txt")
		x.comment(t, "a.txt", "alpha", "on a")

		bin := []byte("\x00\x01\x02\xff\xfe binary\x00")
		if err := os.WriteFile(filepath.Join(x.root, "b.txt"), bin, 0o644); err != nil {
			t.Fatal(err)
		}
		// Wait until look + merge sees the non-text change and enters settleCut
		// (ext.pending == true, DiskConflict == false).
		for end := time.Now().Add(5 * time.Second); bd.MergeNote() == ""; {
			if time.Now().After(end) {
				t.Fatal("premise: b.txt never entered settleCut wait")
			}
			x.s.frame()
			time.Sleep(5 * time.Millisecond)
		}
		if bd.DiskConflict() {
			t.Fatal("premise: expected DiskConflict false during settleCut")
		}

		x.l.W.Run(x.s.h, CmdSend)
		x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
		x.s.settle()

		if got, err := os.ReadFile(filepath.Join(x.root, "b.txt")); err != nil || string(got) != string(bin) {
			t.Errorf("b.txt was overwritten: %q, %v", got, err)
		}
		msg := x.l.W.Message()
		want := "b.txt not saved: replaced with non-text content"
		if !strings.Contains(msg, want) {
			t.Errorf("strip %q lacks %q", msg, want)
		}
	})
}

// Finding 4 (SMALL): notSavedNote formats away DiskConflict reasons wrongly:
// (a) awayText already starts with "not saved: ", so the strip doubles it to
// "b.txt not saved: not saved: ...";
// (b) strings.Contains(why, "deleted") matches a directory named "deleted" in
// the away message and reports "deleted on disk" even though the file exists.
func TestZZSendnc1NotSavedNoteWrongReasonOnAwayPath(t *testing.T) {
	t.Run("dir_named_deleted_reported_as_deleted_on_disk", func(t *testing.T) {
		x := newSendnc1Env(t)
		sub := filepath.Join(x.root, "deleted")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		bPath := filepath.Join(sub, "b.txt")
		if err := os.WriteFile(bPath, []byte("one\ntwo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		bd := x.edit(t, "deleted/b.txt")
		x.comment(t, "a.txt", "alpha", "on a")

		if err := os.Rename(sub, filepath.Join(x.root, "deleted.old")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bPath, []byte("different\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		bd.CheckDisk()
		for end := time.Now().Add(5 * time.Second); !bd.DiskConflict(); {
			if time.Now().After(end) {
				t.Fatal("premise: deleted/b.txt never raised away DiskConflict")
			}
			x.s.frame()
			time.Sleep(5 * time.Millisecond)
		}
		x.s.settle()
		if _, why := bd.Status(); !strings.Contains(why, "now leads to another file") {
			t.Fatalf("premise: unexpected status reason %q", why)
		}

		x.l.W.Run(x.s.h, CmdSend)
		x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
		x.s.settle()

		msg := x.l.W.Message()
		if strings.Contains(msg, "deleted on disk") {
			t.Errorf("strip falsely claims %q for an existing file moved to another folder", msg)
		}
	})

	t.Run("away_reason_doubles_not_saved", func(t *testing.T) {
		x := newSendnc1Env(t)
		sub := filepath.Join(x.root, "sub")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		bPath := filepath.Join(sub, "b.txt")
		if err := os.WriteFile(bPath, []byte("one\ntwo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		bd := x.edit(t, "sub/b.txt")
		x.comment(t, "a.txt", "alpha", "on a")

		if err := os.Rename(sub, filepath.Join(x.root, "sub.old")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bPath, []byte("different\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		bd.CheckDisk()
		for end := time.Now().Add(5 * time.Second); !bd.DiskConflict(); {
			if time.Now().After(end) {
				t.Fatal("premise: sub/b.txt never raised away DiskConflict")
			}
			x.s.frame()
			time.Sleep(5 * time.Millisecond)
		}
		x.s.settle()

		x.l.W.Run(x.s.h, CmdSend)
		x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
		x.s.settle()

		msg := x.l.W.Message()
		if strings.Contains(msg, "not saved: not saved:") {
			t.Errorf("strip doubles \"not saved:\": %q", msg)
		}
	})
}

// Finding 5 (SMALL): if the person closes and discards a refused tab between
// pressing send and the seal, notSavedNote still inspects the stale *tab
// pointer in w.sendRefused (whose closed Document still reports DiskConflict)
// and falsely names the closed tab as "not saved" in the strip.
func TestZZSendnc1ClosedRefusedTabStillNamedInStrip(t *testing.T) {
	x := newSendnc1Env(t)
	bd := x.edit(t, "b.txt")
	x.comment(t, "a.txt", "alpha", "on a")

	bin := []byte("\x00\x01\x02\xff\xfe binary\x00")
	if err := os.WriteFile(filepath.Join(x.root, "b.txt"), bin, 0o644); err != nil {
		t.Fatal(err)
	}
	x.asked(t, bd, "replaced with non-text content")

	x.l.W.Run(x.s.h, CmdSend)
	if !x.l.W.sendPending {
		t.Fatal("premise: expected sendPending before seal")
	}

	// Person closes and discards b.txt before the seal runs.
	bt := x.l.W.tabs["b.txt"]
	if err := x.l.W.closeTabNow(x.s.h, bt, true); err != nil {
		t.Fatal(err)
	}
	if x.l.W.DocumentOf("b.txt") != nil {
		t.Fatal("premise: b.txt should be closed")
	}

	x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
	x.s.settle()

	if msg := x.l.W.Message(); strings.Contains(msg, "b.txt not saved") {
		t.Errorf("strip %q still names b.txt as not saved after the person closed and discarded it", msg)
	}
}

// Finding 6 (SMALL): when one modified tab is refused for a standing question
// (notSaved != "") AND another modified tab fails to save for a different
// reason (SaveFailed, unsaved != ""), seal() returns on notSaved != "" before
// checking unsaved != "", silently hiding the second unsaved file from the strip.
func TestZZSendnc1RefusedTabHidesOtherSaveFailedTabInStrip(t *testing.T) {
	x := newSendnc1Env(t)
	roDir := filepath.Join(x.root, "ro")
	if err := os.MkdirAll(roDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roDir, "c.txt"), []byte("three\nfour\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bd := x.edit(t, "b.txt")
	cd := x.edit(t, "ro/c.txt")
	x.comment(t, "a.txt", "alpha", "on a")

	if err := os.Remove(filepath.Join(x.root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	x.asked(t, bd, "deleted")

	// Make ro/ read-only so ro/c.txt's save fails with SaveFailed (not DiskConflict).
	if err := os.Chmod(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })

	x.l.W.Run(x.s.h, CmdSend)
	x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
	x.s.settle()

	if !cd.Modified() || cd.DiskConflict() {
		t.Fatalf("premise: ro/c.txt should be modified without DiskConflict (mod=%v conflict=%v)", cd.Modified(), cd.DiskConflict())
	}
	msg := x.l.W.Message()
	if !strings.Contains(msg, "c.txt") {
		t.Errorf("strip %q hides unsaved ro/c.txt when b.txt is also refused", msg)
	}
}
