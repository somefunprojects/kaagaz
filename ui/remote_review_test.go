package ui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

func makeSyntheticRemoteCS(root string) (*changeset.ChangeSet, *wsfacts.Facts) {
	oldBytes := []byte("package main\n\nfunc Main() {\n\tprintln(\"old\")\n}\n")
	newBytes := []byte("package main\n\nfunc Main() {\n\tprintln(\"new\")\n}\n")
	res, _ := diffcore.Diff(context.Background(), bytetext.New(oldBytes), bytetext.New(newBytes), diffcore.Options{})
	var changes []changeset.Change
	for _, h := range res.Hunks {
		changes = append(changes, changeset.Change{
			Kind:  changeset.KindHunk,
			Path:  "main.go",
			Hunks: []diffcore.Hunk{h},
		})
	}
	cs := &changeset.ChangeSet{
		Dir: root,
		Base: changeset.Rev{
			Spec:       "HEAD",
			ID:         strings.Repeat("a", 40),
			Tree:       strings.Repeat("b", 40),
			ByName:     true,
			Source:     changeset.SourceRepository,
			Manifest:   strings.Repeat("c", 64),
			ReadByHost: true,
		},
		Files: []*changeset.FileChange{
			{
				Status:  changeset.Modified,
				OldPath: "main.go",
				NewPath: "main.go",
				Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldBytes, Size: int64(len(oldBytes)), Sum: changeset.SumOf(oldBytes)},
				New:     changeset.Entry{Mode: changeset.ModeFile, Data: newBytes, Size: int64(len(newBytes)), Sum: changeset.SumOf(newBytes)},
				Content: changeset.Text,
				Changes: changes,
			},
		},
	}
	facts := &wsfacts.Facts{
		Branch:           "main",
		Head:             strings.Repeat("a", 40),
		UncommittedKnown: true,
		Uncommitted:      []string{"main.go"},
	}
	facts.SetTracked("main.go")
	return cs, facts
}

func TestRemoteReviewLoadAndMoved(t *testing.T) {
	virtualRoot := "/remote/ui-test"
	m := newMemStore(map[string]string{
		filepath.Join(virtualRoot, "main.go"): "package main\n\nfunc Main() {\n\tprintln(\"new\")\n}\n",
	})
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()

	var movedState atomic.Int32 // 0=unchanged, 1=moved, 2=error
	cfg := Config{
		Root:   virtualRoot,
		Remote: true,
		Store:  m,
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
		Strict: true,
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, facts := makeSyntheticRemoteCS(virtualRoot)
			return cs, facts, nil
		},
		ReviewMoved: func(context.Context, *changeset.ChangeSet) (string, error) {
			switch movedState.Load() {
			case 1:
				return "main.go", nil
			case 2:
				return "", errors.New("server restarted")
			default:
				return "", nil
			}
		},
	}

	w, err := New(cfg, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if off := w.ReviewUnavailable(); off != "" {
		t.Fatalf("expected ReviewUnavailable() == \"\", got %q", off)
	}

	var cv testCanvas
	pump := func() {
		w.Frame(nopHost{}, port.FrameInfo{Size: port.Point{X: 1000, Y: 600}, Scale: 1}, &cv, testShaper{})
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pump()
		if len(w.ReviewItems()) > 0 && !w.rv.looking {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(w.ReviewItems()) == 0 {
		t.Fatalf("remote review did not load; text=%q", w.ReviewText())
	}
	if txt := w.ReviewText(); !strings.Contains(txt, "read by host") {
		t.Fatalf("expected \"read by host\" in ReviewText, got:\n%s", txt)
	}
	if cov, _ := w.Coverage(); strings.Contains(cov, claim.ChangedShort) || strings.Contains(cov, claim.Unconfirmed) {
		t.Fatalf("expected clean Coverage when unchanged, got %q", cov)
	}

	// Simulate remote working-tree change -> R61 ChangedSinceLoaded banner.
	movedState.Store(1)
	w.lookAtTree()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pump()
		if cov, _ := w.Coverage(); strings.Contains(cov, claim.ChangedShort) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cov, _ := w.Coverage(); !strings.Contains(cov, claim.ChangedShort) {
		t.Fatalf("expected ChangedSinceLoaded in Coverage after remote move, got %q", cov)
	}

	// Reload with ReviewMoved returning an error (server restart) -> R61's final word, NotChecked (front, 2026-12-11).
	movedState.Store(2)
	w.loadReview()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pump()
		if !w.rv.loading && !w.rv.looking && w.rv.unsure {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cov, _ := w.Coverage(); !strings.Contains(cov, claim.NotChecked) {
		t.Fatalf("expected NotChecked in Coverage when ReviewMoved errors, got %q", cov)
	}
}
