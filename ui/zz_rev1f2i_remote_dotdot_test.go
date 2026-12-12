package ui

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// SERIOUS: On a remote workspace (w.ids == nil), relDisk uses posixpath.Rel,
// which preserves ".." segments. When CheckDisk is given "build/../brandnew.txt"
// (where build/ was listed as ignored at load) or ".git/../brandnew.txt",
// lookForUnaccounted matches the prefix "build/" in ignoredAtLoad and the
// ".git" segment in strings.Split, dropping the notice with 0 looks! A real
// new file at workspace root goes unaccounted for while the review stays
// "1 reviewed · 0 open" with no WITHDRAWN line.
func TestZZRev1F2iRemoteCheckDiskDotDotThroughIgnoredOrGitDropped(t *testing.T) {
	cases := []struct {
		name string
		path string
	}{
		{"through_ignored_dir", "build/../brandnew.txt"},
		{"through_dotgit", ".git/../brandnew.txt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			virtualRoot := "/remote/ui-dotdot"
			m := newMemStore(map[string]string{
				filepath.Join(virtualRoot, "main.go"): "package main\n\nfunc Main() {\n\tprintln(\"new\")\n}\n",
			})
			book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer book.Close()

			var newFileReady atomic.Bool
			var looks atomic.Int32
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
					cs.Ignored = []changeset.IgnoredPath{{Path: "build/", Group: "build/"}}
					return cs, facts, nil
				},
				ReviewMoved: func(context.Context, *changeset.ChangeSet) (string, error) {
					looks.Add(1)
					if newFileReady.Load() {
						return "brandnew.txt", nil
					}
					return "", nil
				},
			}

			w, err := New(cfg, "main.go")
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()

			var cv testCanvas
			pump := func() {
				w.Frame(nopHost{}, port.FrameInfo{Size: port.Point{X: 1000, Y: 600}, Scale: 1}, &cv, testShaper{})
			}
			for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
				pump()
				if len(w.ReviewItems()) > 0 && !w.Busy() {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if w.rv.shown == nil || len(w.rv.shown.Items) != 1 {
				t.Fatalf("premise: want 1 item, got %v", w.rv.shown)
			}
			w.markItem(w.rv.shown.Items[0])
			for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
				pump()
				if !w.Busy() {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if cov, _ := w.Coverage(); cov != "1 reviewed · 0 open" {
				t.Fatalf("premise: cov=%q", cov)
			}

			before := looks.Load()
			newFileReady.Store(true)
			w.CheckDisk(tc.path)
			for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline); {
				pump()
				time.Sleep(10 * time.Millisecond)
			}

			cov, _ := w.Coverage()
			txt := w.ReviewText()
			gotLooks := looks.Load() - before
			if !strings.Contains(cov, "changed since loaded") || !strings.Contains(txt, "WITHDRAWN") {
				// Control: direct "brandnew.txt" marks cleanly.
				w.CheckDisk("brandnew.txt")
				for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
					pump()
					if c, _ := w.Coverage(); strings.Contains(c, "changed since loaded") {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				ctrlCov, _ := w.Coverage()
				t.Fatalf("remote CheckDisk(%q) dropped real new file: looks=%d, cov=%q, first=%q (control CheckDisk(\"brandnew.txt\") cov=%q)",
					tc.path, gotLooks, cov, rev1f2iFirstLine(txt), ctrlCov)
			}
		})
	}
}
