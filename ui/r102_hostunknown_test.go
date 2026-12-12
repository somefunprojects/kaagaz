package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestR102HostCallBeforeFirstFrameIsReported: the port's contract (manager
// ruling 2026-11-27): a workspace made off the host's thread
// (Config.MadeOnHost false) knows the host's thread only from its first
// Frame, so a host call that names a path (Open, DocumentOf, CheckDisk,
// CloseFile, Opening.Show) before it must run inside EnterUI. One that does
// not is reported by the armed guard as "host thread unknown", each call,
// whatever it then touches; inside EnterUI, after a Frame, or on the
// goroutine of a workspace made with MadeOnHost, none is.
func TestR102HostCallBeforeFirstFrameIsReported(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("the guard is not armed")
	}
	for _, tc := range []struct {
		name                            string
		madeOnHost, enterUI, frameFirst bool
		want                            bool
	}{
		{name: "no mark, before the first Frame", want: true},
		{name: "inside EnterUI", enterUI: true},
		{name: "after a Frame", frameFirst: true},
		{name: "made on the host's goroutine", madeOnHost: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newR102On(t) // the host's thread
			var hostG uint64
			host.run(func() { hostG = goid() })
			w := r102HostUnknownWorkspace(t, host, tc.madeOnHost)
			op := w.Place()
			t.Cleanup(op.End)
			loaded := make(chan error, 1)
			go func() { // the read, off the host's thread
				if err := op.For("a.go"); err != nil {
					loaded <- err
					return
				}
				loaded <- op.Load(context.Background())
			}()
			if err := <-loaded; err != nil {
				t.Fatal(err)
			}
			if tc.frameFirst {
				host.run(func() { newSurface(t, w) })
			}
			onHost := func(call string) func(diskguard.Hit) bool {
				head := fmt.Sprintf("goroutine %d [", hostG)
				return func(h diskguard.Hit) bool {
					return h.Op == diskguard.OpHostUnknown && h.Path == call && strings.HasPrefix(h.Stack, head)
				}
			}
			for _, c := range []struct {
				name string
				fn   func()
			}{
				{"Open", func() { _ = w.Open(nopHost{}, "pkg/b.go", nil) }},
				{"DocumentOf", func() { _ = w.DocumentOf("pkg/b.go") }},
				{"CheckDisk", func() { w.CheckDisk("pkg/b.go") }},
				{"CloseFile", func() { _ = w.CloseFile(nopHost{}, "pkg/b.go") }},
				{"Opening.Show", func() { _ = op.Show(nopHost{}, nil) }},
			} {
				if n := len(diskguard.TakeIf(onHost(c.name))); n != 0 {
					t.Fatalf("premise: %d reports of %s before the call", n, c.name)
				}
				host.run(func() {
					defer diskguard.Expect()()
					if tc.enterUI {
						defer w.EnterUI()()
					}
					c.fn()
				})
				got := diskguard.TakeIf(onHost(c.name))
				switch {
				case tc.want && len(got) != 1:
					t.Errorf("%s before the first Frame, outside EnterUI, MadeOnHost false: %d %q reports, want 1", c.name, len(got), diskguard.OpHostUnknown)
				case !tc.want && len(got) != 0:
					t.Errorf("%s: %d %q reports, want none; first:\n%s", c.name, len(got), diskguard.OpHostUnknown, got[0].Stack)
				}
			}
		})
	}
}

// r102HostUnknownWorkspace is a workspace with a.go and pkg/b.go, made on
// host's goroutine with Config.MadeOnHost when madeOnHost, else on another.
func r102HostUnknownWorkspace(t *testing.T, host *r102On, madeOnHost bool) *Workspace {
	t.Helper()
	real := filepath.Join(t.TempDir(), "ws")
	if _, err := NewScratchWorkspace(real, map[string]string{
		"a.go":     "package main\n\nfunc main() {}\n",
		"pkg/b.go": "package pkg\n\nvar b = 1\n",
	}); err != nil {
		t.Fatal(err)
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	var w *Workspace
	makeIt := func() {
		w, err = New(Config{Root: real, Base: "HEAD", Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(),
			Font: testFont(), Strict: true, MadeOnHost: madeOnHost}, "a.go")
	}
	if madeOnHost {
		host.run(makeIt)
	} else {
		done := make(chan struct{})
		go func() { defer close(done); makeIt() }()
		<-done
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	w.SetWake(func() {})
	return w
}
