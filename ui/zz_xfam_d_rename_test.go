// Cross-family review of ui/rename.go (commits 151a03e5f and 53f618dde).

package ui

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// xfamInDoubtStore wraps filestore.Local and returns ErrUnknownOutcome on a
// single Replace call (without writing) when armed.
type xfamInDoubtStore struct {
	filestore.Local
	failNext atomic.Bool
}

func (s *xfamInDoubtStore) Replace(ctx context.Context, path string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	if s.failNext.Swap(false) {
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	return s.Local.Replace(ctx, path, expect, hash, data, opt)
}

func newXfamRenameWorkspaceWithStore(t *testing.T, files map[string]string, open string, store filestore.Store) (*Workspace, string, *surface) {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bk, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bk.Close() })
	w, err := New(Config{
		Root:   dir,
		Store:  store,
		Book:   bk,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
		Strict: true,
	}, open)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s := newSurface(t, w)
	s.settle()
	return w, dir, s
}

// setupBufferMatchesAskedDisk puts a.go in a settled state where:
//   - d.seen is still hash(v0) (the old disk content),
//   - d.state == SaveDiskChanged with d.disk == hash(v2) (from an in-doubt save
//     followed by an external write of v2),
//   - the buffer has been edited to match v2 verbatim,
//   - so d.Modified() == false and d.DiskConflict() == false (bufferIsAskedLocked),
//     yet d.SeenAs() still reports hash(v0).
func setupBufferMatchesAskedDisk(t *testing.T, v0, v2 string) (*Workspace, string, *surface) {
	t.Helper()
	store := &xfamInDoubtStore{}
	w, dir, s := newXfamRenameWorkspaceWithStore(t, map[string]string{"a.go": v0}, "a.go", store)
	path := filepath.Join(dir, "a.go")

	// 1. User makes an unsaved edit and attempts to save; store returns ErrUnknownOutcome.
	w.cur.ed.Replace(s.h, w.cur.doc.Buf.Snapshot().Rev(), []change.Replace{{Start: 0, End: 0, Text: "// unsaved\n"}}, view.ReplaceOpts{})
	s.frame()
	store.failNext.Store(true)
	if !w.cur.doc.Save(false) {
		t.Fatal("setup: Save did not start")
	}
	w.cur.doc.WaitSave()
	s.frame()

	// 2. External writer writes v2 to disk; CheckDisk records SaveDiskChanged
	//    with d.disk = hash(v2) while keeping d.seen = hash(v0).
	if err := os.WriteFile(path, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	w.cur.doc.CheckDisk()
	s.until("disk conflict seen", func() bool {
		s.frame()
		return w.cur.doc.DiskConflict() && !w.cur.doc.Busy()
	})

	// 3. User edits the buffer to match v2 verbatim.
	curLen := w.cur.doc.Buf.Snapshot().Text().Len()
	w.cur.ed.Replace(s.h, w.cur.doc.Buf.Snapshot().Rev(), []change.Replace{{Start: 0, End: curLen, Text: v2}}, view.ReplaceOpts{})
	s.settle()

	if got := w.cur.ed.Text(); got != v2 {
		t.Fatalf("setup: buffer text mismatch:\n%s", got)
	}
	if w.cur.doc.Modified() {
		t.Fatalf("setup: expected Modified()==false when buffer matches asked disk (bufferIsAskedLocked)")
	}
	if w.cur.doc.DiskConflict() {
		t.Fatalf("setup: expected DiskConflict()==false when buffer matches asked disk")
	}
	return w, dir, s
}

// BIG: When bufferIsAskedLocked makes Modified()==false and DiskConflict()==false
// for a buffer matching d.disk (v2), Document.SeenAs() still returns d.seen (hash(v0)).
// validateRenameResult then accepts a FromOpen:false answer whose DiskHash is hash(v0)
// and applies v0's byte offsets directly to v2, corrupting unrelated text in the buffer.
func TestZZXfamDRenameBufferMatchesAskedDiskCorruptsBuffer(t *testing.T) {
	const v0 = "package p\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
	const v2 = "package p\n\n// agent added a long comment here\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"

	w, _, s := setupBufferMatchesAskedDisk(t, v0, v2)

	// Provider returns edits computed on v0 (with DiskHash == sha256(v0)).
	a1 := strings.Index(v0, "Foo() int")
	a2 := strings.Index(v0, "Foo() + 1")
	hashV0 := sha256.Sum256([]byte(v0))
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{Files: []RenameFileEdit{{
			Path:     "a.go",
			FromOpen: false,
			DiskHash: hashV0,
			Edits: []RenameTextEdit{
				{Start: a1, End: a1 + 3, NewText: r.NewName},
				{Start: a2, End: a2 + 3, NewText: r.NewName},
			},
		}}}, nil
	})

	caretOn(t, w, s, "Foo() int")
	w.Run(s.h, CmdRename)
	s.frame()
	if w.inp == nil || w.inp.kind != inputRename {
		t.Fatalf("setup: inputRename did not open (msg=%q)", w.Message())
	}
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	rev2Settle(s, w)

	got := w.cur.ed.Text()
	wantClean := strings.ReplaceAll(v2, "Foo", "Bar")
	if got != v2 && got != wantClean {
		t.Fatalf("rename applied v0 offsets to v2 buffer (corrupted unrelated text):\ngot:\n%s\nwant either unchanged v2 or clean rename:\n%s\nmessage: %q",
			got, wantClean, w.Message())
	}
}

// SMALL (same root cause as above): When buffer matches asked disk (v2) so the
// tab is clean (!Modified(), !DiskConflict()) and equals disk byte-for-byte,
// a valid rename answer computed on disk v2 is falsely refused as "a.go changed on disk"
// because SeenAs() still reports hash(v0).
func TestZZXfamDRenameBufferMatchesAskedDiskFalseRefusal(t *testing.T) {
	const v0 = "package p\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
	const v2 = "package p\n\n// agent added a long comment here\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"

	w, _, s := setupBufferMatchesAskedDisk(t, v0, v2)

	a1 := strings.Index(v2, "Foo() int")
	a2 := strings.Index(v2, "Foo() + 1")
	hashV2 := sha256.Sum256([]byte(v2))
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{Files: []RenameFileEdit{{
			Path:     "a.go",
			FromOpen: false,
			DiskHash: hashV2,
			Edits: []RenameTextEdit{
				{Start: a1, End: a1 + 3, NewText: r.NewName},
				{Start: a2, End: a2 + 3, NewText: r.NewName},
			},
		}}}, nil
	})

	caretOn(t, w, s, "Foo() int")
	w.Run(s.h, CmdRename)
	s.frame()
	if w.inp == nil || w.inp.kind != inputRename {
		t.Fatalf("setup: inputRename did not open (msg=%q)", w.Message())
	}
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	rev2Settle(s, w)

	want := strings.ReplaceAll(v2, "Foo", "Bar")
	if got := w.cur.ed.Text(); got != want {
		t.Fatalf("valid rename on clean buffer matching disk v2 was refused:\ngot:\n%s\nwant:\n%s\nmessage: %q",
			got, want, w.Message())
	}
}

// BIG: When b.go is held in w.tabs only by a closed Review tab (!w.shownBy),
// rename treats b.go as an open file and applies edits in memory only, without
// writing b.go to disk or showing b.go in any tab (keepShown). The summary says
// "renamed Foo to Bar (2 edits in 2 files)", yet b.go on disk still has Foo and
// its unsaved rename is invisible in no open tab.
func TestZZXfamDRenameHiddenReviewBufferLeavesInvisibleUnsavedEdit(t *testing.T) {
	w, s, _ := newSearchIn(t, map[string]string{
		"a.go": renameSampleA,
		"b.go": renameSampleB,
	})
	// Modify b.go on disk so Review holds b.go in w.rv.code.bufs (not a file tab).
	bDisk := renameSampleB + "\n// changed for review\n"
	bPath := filepath.Join(w.cfg.Root, "b.go")
	if err := os.WriteFile(bPath, []byte(bDisk), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.settle()
	b := w.tabs["b.go"]
	if b == nil || b.holds == 0 || w.fileTab(b) != nil {
		t.Fatalf("setup: b.go is not held by review alone (tab=%v)", b != nil)
	}
	// Close the Review tab; because b.go is clean, Review closes silently while
	// w.rv.code.bufs continues to hold w.tabs["b.go"].
	fableCloseReview(t, w, s)
	if w.tabs["b.go"] == nil || w.shownBy(b, true, nil) {
		t.Fatalf("setup: expected b.go in w.tabs but shown in no tab (inTabs=%v shown=%v)",
			w.tabs["b.go"] != nil, w.shownBy(b, true, nil))
	}

	// Focus a.go and rename Foo -> Bar across a.go and b.go.
	a1 := strings.Index(renameSampleA, "Foo() int")
	b1 := strings.Index(bDisk, "Foo()")
	hashA := sha256.Sum256([]byte(renameSampleA))
	hashB := sha256.Sum256([]byte(bDisk))
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{Files: []RenameFileEdit{
			{Path: "a.go", DiskHash: hashA, Edits: []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}}},
			{Path: "b.go", DiskHash: hashB, Edits: []RenameTextEdit{{Start: b1, End: b1 + 3, NewText: r.NewName}}},
		}}, nil
	})

	caretOn(t, w, s, "Foo() int")
	w.Run(s.h, CmdRename)
	s.frame()
	if w.inp == nil || w.inp.kind != inputRename {
		t.Fatalf("setup: inputRename did not open (msg=%q)", w.Message())
	}
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	rev2Settle(s, w)

	if !strings.Contains(w.Message(), "renamed Foo to Bar") {
		t.Fatalf("setup: rename did not succeed; message=%q, b.Modified=%v, shown=%v",
			w.Message(), b.doc.Modified(), w.shownBy(b, true, nil))
	}
	diskBNow, err := os.ReadFile(bPath)
	if err != nil {
		t.Fatal(err)
	}
	bEditedOnDisk := strings.Contains(string(diskBNow), "Bar()")
	bHiddenUnsaved := b.doc.Modified() && !w.shownBy(b, true, nil)
	if bHiddenUnsaved && !bEditedOnDisk {
		t.Fatalf("rename left b.go with unsaved edits in no open tab and untouched on disk (message %q)", w.Message())
	}
}

// SMALL: validateRenameResult only checks files present in res.Files with
// len(fe.Edits) > 0 and never checks the asked file (rn.path). If the asked
// file a.go changes mid-flight (or its entry has empty edits) while res.Files
// carries edits for b.go, rename applies edits to b.go without refusing.
func TestZZXfamDRenameAskedFileChangedMidFlightNotInResult(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{
		"a.go": renameSampleA,
		"b.go": renameSampleB,
	}, "a.go", nil)
	if err := w.Open(s.h, filepath.Join(dir, "b.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.until("b open", func() bool { s.frame(); return w.tabs["b.go"] != nil && !w.Busy() })
	if err := w.Open(s.h, filepath.Join(dir, "a.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.until("a current", func() bool { s.frame(); return w.cur != nil && w.cur.path == "a.go" })

	b1 := strings.Index(renameSampleB, "Foo()")
	hashB := sha256.Sum256([]byte(renameSampleB))
	started, release := make(chan struct{}), make(chan struct{})
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		close(started)
		<-release
		// Result edits b.go and includes a.go with empty edits (skipped at line 542).
		return RenameResult{Files: []RenameFileEdit{
			{Path: "a.go", FromOpen: true, FedRev: 0, Edits: nil},
			{Path: "b.go", FromOpen: false, DiskHash: hashB, Edits: []RenameTextEdit{{Start: b1, End: b1 + 3, NewText: r.NewName}}},
		}}, nil
	})

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	<-started

	// Asked file a.go changes while rename is in flight.
	w.tabs["a.go"].ed.Replace(s.h, w.tabs["a.go"].doc.Buf.Snapshot().Rev(), []change.Replace{{Start: 0, End: 0, Text: "// changed\n"}}, view.ReplaceOpts{})
	s.frame()
	close(release)
	rev2Settle(s, w)

	if got := w.tabs["b.go"].ed.Text(); got != renameSampleB {
		t.Fatalf("asked file a.go changed mid-flight, yet rename applied edits to b.go:\n%s\nmessage: %q", got, w.Message())
	}
}

// SMALL: While rename is running ("renaming…"), inputKey still routes typing
// into w.inp.ed. If the user edits the rename box from "Bar" to "Baz" while
// gopls is answering, the box displays "Baz", yet renameLanded silently applies
// "Bar" and closes the box.
func TestZZXfamDRenameTypingNewNameWhileRunningAppliesOldName(t *testing.T) {
	w, _, s := newRenameWorkspace(t, map[string]string{"a.go": renameSampleA}, "a.go", nil)
	a1 := strings.Index(renameSampleA, "Foo() int")
	hashA := sha256.Sum256([]byte(renameSampleA))
	started, release := make(chan struct{}), make(chan struct{})
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		close(started)
		<-release
		return RenameResult{Files: []RenameFileEdit{{
			Path:     "a.go",
			DiskHash: hashA,
			Edits:    []RenameTextEdit{{Start: a1, End: a1 + 3, NewText: r.NewName}},
		}}}, nil
	})

	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	<-started

	// While "renaming…" is in flight, user changes the box text from "Bar" to "Baz".
	s.press(port.KeyBackspace, 0)
	s.typ("z")
	s.frame()
	boxText := w.inp.ed.Text()
	close(release)
	rev2Settle(s, w)

	// If the box accepted the edit so the screen showed "Baz", applying "Bar"
	// contradicts what the user saw in the rename box.
	if boxText == "Baz" && strings.Contains(w.cur.ed.Text(), "func Bar()") {
		t.Fatalf("rename box showed %q while running, yet rename silently applied Bar:\n%s\nmessage: %q",
			boxText, w.cur.ed.Text(), w.Message())
	}
}
