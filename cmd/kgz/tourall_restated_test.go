//go:build darwin || cgo

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// Restated by the manager (Claude Opus 5.5) from TestZZTourAllOlderEditorDoesNotShowPartialTour
// (zz_tourall_compat_test.go, removed: it set ShowRequest.ParseProblems, a field
// round 2 dropped). Same promise, stated without the field: a tour kgz's own parse
// refuses is never sent to Show, so no editor, old or new, shows part of it.
type showCounting struct {
	wire.Editor
	shows *atomic.Int32
}

func (o showCounting) Show(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	o.shows.Add(1)
	return o.Editor.Show(ctx, r)
}

func TestTourAllRestatedLocallyBadTourNeverReachesShow(t *testing.T) {
	x := startLive(t)
	dir, err := os.MkdirTemp("", "dtc-old")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	oldSock := filepath.Join(dir, "old.sock")
	ln, err := sock.Listen(oldSock)
	if err != nil {
		t.Fatal(err)
	}
	ctl := ui.NewControl(x.l.W, wire.NewHub(nil))
	var shows atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = wire.ServeListener(ctx, ln, showCounting{Editor: ctl, shows: &shows}, wire.Options{Peer: "old editor"})
	}()
	t.Cleanup(func() { cancel(); _ = ln.Close(); <-done })

	tourFile := filepath.Join(t.TempDir(), "partial.txt")
	content := "# T\n\nbad stop.\n" + uiSample() + ":5-3\n\ngood stop.\n" + uiSample() + ":1-2\n"
	if err := os.WriteFile(tourFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{sock.EnvSocket: ln.Addr(), sock.EnvSession: "term-old"}
	code, out, errs := x.dt(t, env, x.root, "tour", tourFile)
	for end := time.Now().Add(200 * time.Millisecond); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		x.off.Frame(time.Now())
	}
	if code == exitOK || strings.Contains(out, "shown") || x.l.W.Multibuffer() != nil {
		t.Fatalf("a partial tour was shown instead of refused: code=%d out=%q errs=%q", code, out, errs)
	}
	if n := shows.Load(); n != 0 {
		t.Fatalf("kgz sent a locally refused tour to Show %d time(s)", n)
	}
}
