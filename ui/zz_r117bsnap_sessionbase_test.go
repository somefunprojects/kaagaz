package ui

import (
	"path/filepath"
	"strings"
	"testing"
)

// R117 B piece 1 review: the scratch workspace (kgz with no arguments,
// OpenLoop with Base == "") used to review against a session snapshot that
// was kept in StateDir, so that "a restart therefore reviews against the
// same base" (the deleted sessionSnapshot's doc). AutoBase now pins
// "session start" in memory only (reviewPane.sessionHead). These tests ask
// whether that base still holds when something commits during the session.

func r117bsnapPaths(l *Loop) []string {
	var ps []string
	if d := l.W.rv.shown; d != nil {
		for _, it := range d.Items {
			p := it.NewPath
			if p == "" {
				p = it.OldPath
			}
			ps = append(ps, p)
		}
	}
	return ps
}

func r117bsnapHas(ps []string, p string) bool {
	for _, q := range ps {
		if q == p {
			return true
		}
	}
	return false
}

// An agent commits its work during a scratch session; the person restarts
// kgz. The work it committed must still be under review: the base is the
// session's start, as the header says ("session start"), not whatever HEAD
// is at the restart. Before the deletion the snapshot in StateDir held it.
func TestZZR117bsnapRestartKeepsSessionStartBase(t *testing.T) {
	dir := t.TempDir()
	root, state := filepath.Join(dir, "ws"), filepath.Join(dir, "state")
	if _, err := NewScratchWorkspace(root, map[string]string{"a.go": "package a\n\nconst A = 1\n"}); err != nil {
		t.Fatal(err)
	}
	open := func() *Loop {
		l, err := OpenLoop(LoopOptions{Root: root, StateDir: state, Open: "a.go", Font: testFont(), ManualAgent: true})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := open()
	s := newSurface(t, l.W)
	s.settle()
	if l.W.rv.shown == nil {
		l.Close()
		t.Fatal("review did not load")
	}
	if got := l.W.rv.baseSpec; got != "session start" {
		t.Logf("base spec at open = %q", got)
	}

	// the agent edits and commits during the session
	uiMBWrite(t, root, "a.go", "package a\n\nconst A = 2\n")
	uiMBGit(t, root, "commit", "-q", "-am", "agent work")
	l.W.Run(s.h, CmdReviewReload)
	s.settle()
	if ps := r117bsnapPaths(l); !r117bsnapHas(ps, "a.go") {
		l.Close()
		t.Fatalf("within the session a commit moved the base: a.go no longer under review (items %v, base %q)", ps, l.W.rv.baseSpec)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	// restart on the same state directory
	l2 := open()
	defer l2.Close()
	s2 := newSurface(t, l2.W)
	s2.settle()
	if ps := r117bsnapPaths(l2); !r117bsnapHas(ps, "a.go") {
		t.Errorf("after a restart the base moved to the agent's commit: a.go, changed in this session, is no longer under review "+
			"(items %v, header %q); the session snapshot used to keep the session's base across restarts", ps, l2.W.sinceLine())
	}
}

// A folder whose branch is neither main nor master and that has no origin
// (gitlist.BaseNoDefault): ResolveBase uses SessionHead when given one, and
// BaseKind.IsSessionPin counts BaseNoDefault as a session pin, but
// loadReviewSpec records the pin only for BaseOnDefault. A commit during the
// session then moves the base to the new HEAD and the committed work drops
// out of review. (Before R117 B, OpenLoop with Base == "" reviewed such a
// folder against its session snapshot.)
func TestZZR117bsnapNoDefaultBranchCommitKeepsSessionBase(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	uiMBGit(t, dir, "init", "-q", "-b", "work", root)
	uiMBWrite(t, root, "a.go", "package a\n\nconst A = 1\n")
	uiMBGit(t, root, "add", ".")
	uiMBGit(t, root, "commit", "-q", "-m", "start")
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	if l.W.rv.shown == nil {
		t.Fatal("review did not load")
	}
	uiMBWrite(t, root, "a.go", "package a\n\nconst A = 2\n")
	uiMBGit(t, root, "commit", "-q", "-am", "agent work")
	l.W.Run(s.h, CmdReviewReload)
	s.settle()
	if ps := r117bsnapPaths(l); !r117bsnapHas(ps, "a.go") {
		t.Errorf("a commit during the session moved the base (%q, message %q): a.go, changed in this session, is no longer under review (items %v)",
			l.W.rv.baseSpec, l.W.Message(), ps)
	}
	if strings.Contains(l.W.Message(), "Base moved") {
		t.Logf("said: %q", l.W.Message())
	}
}
