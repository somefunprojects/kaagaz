package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG: Once a lookup records a path in w.libs (kept for the workspace's life),
// w.rel / w.relDisk (ui/workspace.go:803, :951) trust exact string equality
// without re-evaluating symlinks or re-checking gopls's roots. If the outside
// file is later replaced by a symlink pointing outside both GOROOT and
// GOMODCACHE, reopening it (or Workspace.Open / follow) reads and displays the
// arbitrary outside target.
func TestZZODLibSymlinkSwapOpensOutsideTwoRoots(t *testing.T) {
	r := newOutsideRig(t)
	w, s := r.w, r.s
	a := filepath.Join(r.root, "a.go")
	r.answer("def", a, 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdDefinition)
	r.wantAt(r.client, "Get")

	// Close the outside tab, then swap r.client to a symlink pointing outside
	// both GOROOT and GOMODCACHE.
	w.closeTab(s.h, r.client)
	s.settle()

	secretDir := t.TempDir()
	secretFile := filepath.Join(secretDir, "secret.txt")
	const secretBody = "TOP_SECRET_OUTSIDE_BOTH_ROOTS\n"
	if err := os.WriteFile(secretFile, []byte(secretBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(r.client); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretFile, r.client); err != nil {
		t.Fatal(err)
	}

	// Reopening via Workspace.Open (or a second lookup / follow) must never
	// read a file whose realpath lies outside GOROOT and GOMODCACHE.
	_ = w.Open(s.h, r.client, nil)
	s.settle()
	if w.cur != nil && strings.Contains(w.cur.doc.Buf.Snapshot().Text().String(), "TOP_SECRET_OUTSIDE_BOTH_ROOTS") {
		t.Fatalf("opened and read file outside GOROOT and GOMODCACHE via stale w.libs symlink: path=%s", w.cur.path)
	}
}

// SMALL: Multi-hit references/implementations that include an outside library
// file open a results multibuffer, where ui/mbuf/mbuf.go:541 rejects any
// ReadOnlyReason() document with "the file is read-only", replacing the code
// excerpt with an unnavigable error notice.
func TestZZODMultiHitRefsWithOutsideFileShowsCode(t *testing.T) {
	r := newOutsideRig(t)
	w := r.w
	a := filepath.Join(r.root, "a.go")
	r.answer("def", a, 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdDefinition)
	r.wantAt(r.client, "Get")

	r.answer("refs", r.client, 3, 6,
		lookup.Loc{Path: a, Line: 6, Col: 7},
		lookup.Loc{Path: r.client, Line: 3, Col: 6},
	)
	r.at("Get", CmdReferences)

	mb := w.focusedResults()
	if mb == nil {
		t.Fatalf("expected results multibuffer for 2-hit refs, msg=%q", w.Message())
	}
	var gotNotice string
	var sawOutsideCode bool
	snap := mb.m.Snapshot()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadNotice {
			for _, c := range it.Head.Cells {
				if strings.Contains(c.Text, "read-only") {
					gotNotice = c.Text
				}
			}
		}
		if it.Kind == view.TextWindow && it.Text != nil && it.Text.Path == r.client {
			sawOutsideCode = true
		}
	}
	if !sawOutsideCode || gotNotice != "" {
		t.Fatalf("outside ref excerpt broken in multibuffer: sawCode=%v notice=%q", sawOutsideCode, gotNotice)
	}
}

// SMALL: ui/rename.go:106 (openRename) does not check ReadOnlyReason / isLib,
// so pressing CmdRename on an outside read-only tab opens the rename input box.
func TestZZODRenameOnOutsideTabRefusesReadOnly(t *testing.T) {
	r := newOutsideRig(t)
	w, s := r.w, r.s
	a := filepath.Join(r.root, "a.go")
	r.answer("def", a, 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdDefinition)
	r.wantAt(r.client, "Get")

	w.Run(s.h, CmdRename)
	s.settle()
	if w.inp != nil && w.inp.kind == inputRename {
		t.Fatalf("CmdRename opened rename input on read-only outside tab %s", w.cur.path)
	}
}

// SMALL: ui/replace_files.go:200 scans all open w.tabs without skipping
// w.isLib(relPath), so an open outside library tab appears in Replace-in-Files
// preview as "1 read-only" (promise: outside tabs are not in search).
func TestZZODReplaceInFilesIgnoresOpenOutsideTab(t *testing.T) {
	r := newOutsideRig(t)
	w, s := r.w, r.s
	a := filepath.Join(r.root, "a.go")
	r.answer("def", a, 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdDefinition)
	r.wantAt(r.client, "Get")

	NewControl(w, wire.NewHub(nil)).SetSearch(func(_ context.Context, _ wire.SearchRequest) (wire.LookupResult, error) {
		return wire.LookupResult{Layer: wire.LayerIndex}, nil
	})
	w.Run(s.h, CmdReplaceInFiles)
	if w.inp == nil || w.inp.search == nil {
		t.Fatal("replace-in-files slot did not open")
	}
	w.inp.ed.SelectRange(paneHost{s.h}, 0, len(w.inp.ed.Text()))
	w.inp.ed.Exec(paneHost{s.h}, "edit.insert", view.Args{Text: "Get"})
	w.replaceFilesPreview(s.h)
	s.settle()
	if strings.Contains(w.inp.search.say, "read-only") {
		t.Fatalf("Replace-in-Files included open outside tab: say=%q", w.inp.search.say)
	}
}

// NIT: ui/commentbutton.go:23 (CommentReady) does not check ReadOnlyReason,
// so the blue '+' comment button still renders in the gutter of read-only
// outside tabs (as seen in outside-def.png).
func TestZZODCommentButtonHiddenOnOutsideTab(t *testing.T) {
	r := newOutsideRig(t)
	w, s := r.w, r.s
	a := filepath.Join(r.root, "a.go")
	r.answer("def", a, 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6})
	r.at("Get", CmdDefinition)
	r.wantAt(r.client, "Get")
	s.frame()

	if line, _, _, ok := w.CommentButton(); ok {
		t.Fatalf("comment '+' button shown on read-only outside tab at line %d (want hidden)", line)
	}
	_ = port.Point{}
}
