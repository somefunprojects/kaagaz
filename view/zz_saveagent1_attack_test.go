package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review rv/saveagent-r1 of d67bc2a9b (the front's ruling amending R39 (1):
// a save of a tab with nothing unsaved never writes over a change on disk not
// brought in yet). Real store, poll an hour away: every look is the test's.

// sa1Rename is an agent's atomic write: a temp file renamed over the name
// (sed -i, gofmt, most "write file" tools): a new inode at the same entry.
func sa1Rename(t *testing.T, path, text string) {
	t.Helper()
	tmp := path + ".agent.tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

// sa1Store is the real store with a hook run once, at the first Replace,
// before the store is called (the save is past its decision, at the store).
type sa1Store struct {
	filestore.Local
	once   sync.Once
	before func()
}

func (s *sa1Store) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, b []byte, opt filestore.Options) (filestore.Result, error) {
	if s.before != nil {
		s.once.Do(s.before)
	}
	return s.Local.Replace(ctx, name, expect, h, b, opt)
}

func sa1Open(t *testing.T, st filestore.Store, path string) *Document {
	t.Helper()
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// Q1: an agent's write by rename, unseen, then cmd-S twice (the second is
// what a person does after a refusal). Neither may write the old text.
func TestZZSaveagent1RenameWriteUnseenThenSaveTwice(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	d := fabOpen(t, p, buffer.Options{})
	agent := "one\ntwo\nthree by the agent\n"
	sa1Rename(t, p, agent)

	ed := NewEditor(d, port.FontSpec{})
	ed.saveKey(false)
	d.WaitSave()
	if got := fabDisk(t, p); got != agent {
		t.Fatalf("first cmd-S wrote over the agent's rename-write: disk %q", got)
	}
	ed.saveKey(false)
	d.WaitSave()
	if got := fabDisk(t, p); got != agent {
		st, why := d.Status()
		t.Fatalf("second cmd-S wrote over the agent's rename-write: disk %q (state %d %q)", got, st, why)
	}
	waitText(t, d, agent)
}

// Q1/Q2: the tab becomes dirty after cmd-S decided (clean) and before the
// store; an agent's write lands at the same moment. The agent's bytes stay,
// and the person's typing is neither lost nor marked saved.
func TestZZSaveagent1DirtyAfterDecisionAgentAtStore(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\n")
	st := &sa1Store{Local: filestore.Local{Poll: time.Hour}}
	d := sa1Open(t, st, p)
	agent := "one\ntwo\nthree\nfour by the agent\n"
	st.before = func() {
		fabType(t, d, "two", "mine ")
		fabWrite(t, p, agent)
	}
	tk, ok := d.SaveTicket(false)
	if !ok {
		t.Fatal("premise: the clean save did not start")
	}
	d.WaitSave()
	if got := fabDisk(t, p); got != agent {
		t.Fatalf("disk %q, want the agent's %q", got, agent)
	}
	if o, _ := d.Outcome(tk); o == SaveLanded {
		t.Errorf("ticket says landed; nothing was written")
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && !strings.Contains(fabText(d), "four by the agent"); time.Sleep(10 * time.Millisecond) {
		d.MergeDisk(Agent)
		d.WaitSave()
	}
	if txt := fabText(d); !strings.Contains(txt, "mine two") || !strings.Contains(txt, "four by the agent") {
		t.Errorf("buffer %q: want the person's typing and the agent's line", txt)
	}
	if !d.Modified() {
		t.Errorf("the person's typing is shown as saved (no dot)")
	}
}

// Q2: the person types the moment cmd-S was refused and the bring-in runs.
func TestZZSaveagent1TypeDuringBringIn(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\n")
	d := fabOpen(t, p, buffer.Options{})
	agent := "one\ntwo\nthree\nfour by the agent\n"
	fabWrite(t, p, agent)
	d.CheckDisk()
	ed := NewEditor(d, port.FontSpec{})
	if r := ed.saveKey(false); r != Failed {
		t.Fatalf("premise: cmd-S result %v, want refused", r)
	}
	fabType(t, d, "two", "mine ") // during the merge's settle read
	d.WaitSave()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && !strings.Contains(fabText(d), "four by the agent"); time.Sleep(10 * time.Millisecond) {
		d.MergeDisk(Agent)
		d.WaitSave()
	}
	if txt := fabText(d); !strings.Contains(txt, "mine two") || !strings.Contains(txt, "four by the agent") {
		t.Errorf("buffer %q: want the person's typing and the agent's line", txt)
	}
	if !d.Modified() {
		t.Errorf("typing not shown unsaved")
	}
	if got := fabDisk(t, p); got != agent {
		t.Errorf("disk %q", got)
	}
}

// Q1: cmd-S queued behind a merge; a second agent write lands while that
// merge settles. The queued save, clean when it starts, writes nothing.
func TestZZSaveagent1QueuedBehindMergeSecondAgentWrite(t *testing.T) {
	old := settleRead
	settleRead = 150 * time.Millisecond
	t.Cleanup(func() { settleRead = old })
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\n")
	d := fabOpen(t, p, buffer.Options{})
	fabWrite(t, p, "one\ntwo\nthree\nfour A1\n")
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: merge did not start")
	}
	a2 := "one\ntwo\nthree\nfour A1\nfive A2\n"
	fabWrite(t, p, a2) // during the merge's settle read
	ed := NewEditor(d, port.FontSpec{})
	ed.saveKey(false) // queued behind the merge
	d.WaitSave()
	if got := fabDisk(t, p); got != a2 {
		t.Fatalf("queued clean save wrote over the second agent write: disk %q", got)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && fabText(d) != a2; time.Sleep(10 * time.Millisecond) {
		d.MergeDisk(Agent)
		d.WaitSave()
	}
	if fabText(d) != a2 || d.Modified() || d.SaveOwed() || d.SaveFailure() != "" {
		t.Errorf("after: buffer %q modified %v owed %v failure %q", fabText(d), d.Modified(), d.SaveOwed(), d.SaveFailure())
	}
}

// Q1: Save all / a host's SaveTicket(noConflict) on a clean tab over a found
// change: nothing written, nothing owed, no failure left standing.
func TestZZSaveagent1SaveAllCleanPending(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	d := fabOpen(t, p, buffer.Options{})
	agent := "one\nTWO by the agent\n"
	fabWrite(t, p, agent)
	d.CheckDisk()
	if _, ok := d.SaveTicket(true); ok {
		t.Error("save all took a clean save over a found change")
	}
	d.WaitSave()
	if got := fabDisk(t, p); got != agent {
		t.Fatalf("disk %q", got)
	}
	waitText(t, d, agent)
	if d.SaveOwed() || d.SaveFailure() != "" || d.Modified() {
		t.Errorf("owed %v failure %q modified %v", d.SaveOwed(), d.SaveFailure(), d.Modified())
	}
}

// Q5: a dirty tab still wins when the agent's write lands at the store
// (between the decision and the store), and says so.
func TestZZSaveagent1DirtyStillWinsAtStore(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	st := &sa1Store{Local: filestore.Local{Poll: time.Hour}}
	d := sa1Open(t, st, p)
	fabType(t, d, "two", "mine ")
	st.before = func() { sa1Rename(t, p, "one\ntwo\nagent\n") }
	if !d.Save(false) {
		t.Fatal("premise: not started")
	}
	d.WaitSave()
	if got, want := fabDisk(t, p), "one\nmine two\n"; got != want {
		t.Fatalf("disk %q, want the person's %q", got, want)
	}
	if n := d.SavedNote(); n != "overwrote unmerged disk changes" {
		t.Errorf("saved note %q", n)
	}
}

// Q1 (asked, not raced): an agent deletes the file (git rm, a refactor);
// the tab has nothing unsaved; the person's habitual cmd-S. Nothing of the
// person's is in the tab, yet the save brings the deleted file back.
func TestZZSaveagent1CleanTabSaveRecreatesAgentDeletedFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	d := fabOpen(t, p, buffer.Options{})
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if d.Modified() {
		t.Fatal("premise: tab not clean")
	}
	ed := NewEditor(d, port.FontSpec{})
	ed.saveKey(false)
	d.WaitSave()
	if _, err := os.Stat(p); err == nil {
		t.Errorf("a clean tab's cmd-S recreated the file the agent deleted")
	}
}

// sa1Delete is the person deleting the first occurrence of s (a backspace
// run, not an undo).
func sa1Delete(t *testing.T, d *Document, s string) {
	t.Helper()
	cur := d.Buf.Snapshot()
	at := strings.Index(cur.Text().String(), s)
	if at < 0 {
		t.Fatalf("deleting: %q not in buffer", s)
	}
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: at, End: at + len(s), Text: ""})
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew, HeadOnly: true})
	if err != nil || res.Stale || len(res.Conflicts) != 0 {
		t.Fatalf("deleting: %v %+v", err, res)
	}
}

// Q2/Q5: the person typed a character and backspaced it: the text is the
// file's exactly, nothing of theirs is in it, but the tab counts as
// unsaved (an edit is a difference without comparing). An agent's write
// then lands, unseen; cmd-S writes the old text over it as "the person's".
func TestZZSaveagent1TypedAndBackspacedOverwritesAgent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	old := "one\ntwo\n"
	fabWrite(t, p, old)
	d := fabOpen(t, p, buffer.Options{})
	fabType(t, d, "two", "x")
	sa1Delete(t, d, "x")
	if fabText(d) != old || !d.Modified() {
		t.Fatalf("premise: buffer %q, modified %v", fabText(d), d.Modified())
	}
	agent := "one\ntwo\nthree by the agent\n"
	fabWrite(t, p, agent)
	d.Save(false)
	d.WaitSave()
	if got := fabDisk(t, p); got != agent {
		t.Errorf("a save whose text is the file's own (typed and backspaced) wrote over the agent's write: disk %q, note %q, modified-before-save true", got, d.SavedNote())
	}
}
