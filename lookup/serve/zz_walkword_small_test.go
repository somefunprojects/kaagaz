package serve

// t3/walk-word-small (front's ruling 2026-12-11): with the real front, an
// answer by name says plain "by name" whatever gopls is doing: not running,
// starting, in a crash's backoff, refused at the cap.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
)

// smallRig: defFastFunc on the real front running script as gopls; the
// statuses it sends.
func smallRig(t *testing.T, script string, o front.Options) (ui.DefFastFunc, chan front.Status) {
	t.Helper()
	top := gwr3Repo(t, map[string]string{"go.mod": afMod, "a.go": afUse, "b.go": afDef})
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	o.Binary = filepath.Join(t.TempDir(), "gopls")
	if err := os.WriteFile(o.Binary, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fr := front.New(o)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	statuses := make(chan front.Status, 64)
	h := fr.Handle(ws.ID().Root, front.ModeGopls, func(s front.Status) { statuses <- s })
	t.Cleanup(h.Release)
	lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, nil).(lookupwire.Fast)
	return defFastFunc(lk, context.Background()), statuses
}

func plainByName(t *testing.T, fn ui.DefFastFunc, what string) {
	t.Helper()
	v, c, err := fn(context.Background(), warmReq)
	if err != nil || c != nil || v.Fallback != lookup.NoteByName || strings.Contains(strings.Join(v.Notes, "|"), "gopls") || hitsOf(v) != "b.go:3" {
		t.Fatalf("%s: confirm %v, %v, %q %q", what, c != nil, err, v.Fallback, v.Notes)
	}
}

func waitStatus(t *testing.T, statuses chan front.Status, want front.Status) {
	t.Helper()
	for end := time.After(10 * time.Second); ; {
		select {
		case s := <-statuses:
			if s == want {
				return
			}
		case <-end:
			t.Fatalf("no status %q", want)
		}
	}
}

func TestWalkWordSmallRealFront(t *testing.T) {
	t.Run("not running, then starting", func(t *testing.T) {
		fn, statuses := smallRig(t, "exec sleep 600", front.Options{}) // never answers initialize
		plainByName(t, fn, "not running")
		waitStatus(t, statuses, front.StatusStarting) // the warm's start
		plainByName(t, fn, "starting")
	})
	t.Run("a crash's backoff", func(t *testing.T) {
		fn, statuses := smallRig(t, "exit 1", front.Options{})
		plainByName(t, fn, "not running")
		waitStatus(t, statuses, front.StatusFailed)
		plainByName(t, fn, "crashed")
	})
	t.Run("at the cap", func(t *testing.T) {
		dir := t.TempDir()
		held, err := os.OpenFile(filepath.Join(dir, "lookup-0000000000000000.lock"), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "lookup.slots"), []byte(filepath.Base(held.Name())+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		fn, statuses := smallRig(t, "exec sleep 600", front.Options{LockDir: dir, Cap: 1})
		plainByName(t, fn, "not running")
		waitStatus(t, statuses, front.StatusCap)
		plainByName(t, fn, "at the cap")
	})
}
