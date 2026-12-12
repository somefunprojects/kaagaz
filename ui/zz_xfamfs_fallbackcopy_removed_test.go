package ui

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func xfamFallbackDiffFC(t *testing.T, rel, oldText, newText string) *changeset.FileChange {
	t.Helper()
	oldBytes, newBytes := []byte(oldText), []byte(newText)
	res, err := diffcore.Diff(context.Background(), bytetext.New(oldBytes), bytetext.New(newBytes), diffcore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return &changeset.FileChange{
		Status:  changeset.Modified,
		OldPath: rel,
		NewPath: rel,
		Content: changeset.Text,
		Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldBytes, Size: int64(len(oldBytes)), Sum: sha256.Sum256(oldBytes)},
		New:     changeset.Entry{Mode: changeset.ModeFile, Data: newBytes, Size: int64(len(newBytes)), Sum: sha256.Sum256(newBytes)},
		Changes: []changeset.Change{{
			Kind:    changeset.KindHunk,
			Path:    rel,
			Content: changeset.Text,
			Hunks:   res.Hunks,
		}},
	}
}

// When reviewcomp falls back to fallbackCopy (hidden/invisible Unicode chars,
// mixed line endings, non-UTF-8, etc.), it builds a fixed view.TextItem with
// Window == nil and Loading == nil whose document text contains synthetic diff
// markup including LineOld (removed lines) and LineHunk ("@@ ..."). reviewPart
// searches the whole fallbackCopy document, matching removed lines while the
// count line claims "removed lines not searched".
func TestZZXfamFSFallbackCopySearchesRemovedLines(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	files["a/a.go"] = rfA0
	files["b/b.go"] = "package b\n\nfunc B() int {\n\treturn 1 // removed_only_secret\n}\n"
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
		l.Close()
	})
	s := newSurface(t, l.W)
	s.settle()

	// Add a zero-width space (\u200b) on the modified line of b/b.go so
	// reviewcomp cannot bind it live or via bindCopy and emits fallbackCopy.
	fcWrite(t, root, "a/a.go", rfA1)
	fcWrite(t, root, "b/b.go", "package b\n\nfunc B() int {\n\treturn 2 // added_hidden\u200b\n}\n")
	l.W.Run(s.h, CmdReviewReload)
	s.until("review with fallbackCopy built", func() bool {
		return !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding() && l.W.rv.shown != nil &&
			len(ffItemsOf(l.W, "a/a.go")) >= 1 && len(ffItemsOf(l.W, "b/b.go")) >= 1
	})
	l.W.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}

	// Search for text that exists ONLY on the removed line of b/b.go.
	rfFind(l.W, s, "removed_only_secret")
	got := l.W.FindCount()
	if !strings.HasPrefix(got, "no matches") {
		t.Fatalf("removed line in fallbackCopy was searched and matched: FindCount() = %q, want no matches (removed lines are never searched)", got)
	}
}

type xfamBlockReadStore struct {
	filestore.Store
	suffix  string
	once    sync.Once
	entered chan struct{}
	unblock chan struct{}
}

func (s *xfamBlockReadStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if strings.HasSuffix(filepath.ToSlash(name), s.suffix) {
		s.once.Do(func() { close(s.entered) })
		select {
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		case <-s.unblock:
		}
	}
	return s.Store.Read(ctx, name)
}

// While a live review file's async disk read is still in flight (Acquire
// returns ErrLoading), reviewcomp sets liveLoading=true, skips bindCopy, and
// emits fallbackCopy (Window == nil, Loading == nil). reviewParts fails to
// count the loading file as "1 file not searched" and searches its removed
// lines instead.
func TestZZXfamFSLoadingFileNotCountedAndSearchesRemoved(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bOld := "package b\n\nfunc B() int {\n\treturn 1 // loading_removed_only\n}\n"
	bNew := "package b\n\nfunc B() int {\n\treturn 2 // loading_added_only\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(rfA1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte(bNew), 0o644); err != nil {
		t.Fatal(err)
	}
	cs := &changeset.ChangeSet{
		Dir:   dir,
		Base:  changeset.Rev{Spec: "HEAD", ID: "0000000000000000000000000000000000000001", Tree: "0000000000000000000000000000000000000001", Source: changeset.SourceRepository},
		Files: []*changeset.FileChange{xfamFallbackDiffFC(t, "a.go", rfA0, rfA1), xfamFallbackDiffFC(t, "b.go", bOld, bNew)},
	}

	st := &xfamBlockReadStore{
		Store:   filestore.Local{},
		suffix:  "/b.go",
		entered: make(chan struct{}),
		unblock: make(chan struct{}),
	}
	t.Cleanup(func() { close(st.unblock) })

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	w, err := New(Config{
		Root: dir, Base: "HEAD", Store: st, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(),
		Port: fake.New(), Strict: true,
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return cs, nil, nil
		},
	}, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	w.SetWake(func() {})
	h, c, sh := &testHost{}, &testCanvas{}, testShaper{W: 8}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	frame := func() {
		now = now.Add(16 * time.Millisecond)
		w.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 1200, Y: 900}, Scale: 1}, c, sh)
	}

	// Build while b.go's disk read is held in flight (loading).
	deadline := time.Now().Add(10 * time.Second)
	for w.rv.shown == nil || w.rv.loading || w.codeBuilding() || w.ReviewComposite().Doc == nil {
		frame()
		if time.Now().After(deadline) {
			t.Fatal("review did not finish initial composite build while b.go is loading")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-st.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: b.go read never started")
	}
	w.Event(h, port.FocusEvent{Focused: true})
	w.setFocus(h, paneRight)
	for range 3 {
		frame()
	}
	// premise: a.go's own read (not held) has landed and its excerpt is live, so
	// b.go is the only file find cannot search (under load a.go can still be reading)
	aLive := func() bool {
		ms := w.ReviewComposite()
		for i := 0; ms.Doc != nil && i < ms.Len(); i++ {
			if it := ms.Item(i); it.Kind == view.TextWindow && it.Text != nil && strings.HasSuffix(filepath.ToSlash(it.Text.Path), "a.go") {
				if _, ok := reviewPart(it); ok {
					return true
				}
			}
		}
		return false
	}
	deadline = time.Now().Add(10 * time.Second)
	for !aLive() {
		frame()
		if time.Now().After(deadline) {
			t.Fatal("premise: a.go's excerpt never went live")
		}
		time.Sleep(time.Millisecond)
	}

	// Open find while b.go is still loading.
	w.Run(h, CmdFind)
	frame()
	(&Driver{W: w, H: h}).Type("loading_removed_only")
	frame()

	got := w.FindCount()
	if !strings.HasPrefix(got, "no matches") || !strings.Contains(got, "1 file not searched") {
		t.Fatalf("loading file b.go was not counted as unsearched and/or its removed lines were searched: FindCount() = %q", got)
	}
}
