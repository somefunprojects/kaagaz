package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// BIG-on-editor (OPEN QUESTION; newly reachable interactively and in embed via
// cmd-N): when a folder is missing when a new tab opens (!d.at.Valid(), !d.base.ok)
// and later appears as a symlink to a directory outside w.cfg.Root before the
// first save, cmd-S follows that symlink and creates the file outside the
// workspace root.
//
// Why: ui.Workspace/OpenLoop/embed/kgz construct filestore.Local with Root=="",
// and view/saveidentity.go:465 ("a link there never followed") only disables
// following a symlink at the leaf filename (local.go:68-71, 887). Parent
// directories still open via OpenDir, which follows symlinks.
//
// Already reachable on editor via w.Open(h, "gone/escape.go", nil), ui.New,
// or view.OpenDocument; newly exposed interactively in an open workspace and
// in embed.Editor by cmd-N.
func TestZZNewFileR1MissingFolderBecomesSymlinkOutsideRoot(t *testing.T) {
	root, w, s := newNF(t)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.nf("gone/escape.go")
	s.typ("secret\n")
	if err := os.Symlink(outside, filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	s.tap("cmd-S")
	if onDisk(outside, "escape.go") {
		t.Fatalf("BIG-on-editor: cmd-S created file outside workspace root through symlinked folder that appeared after open: %s", filepath.Join(outside, "escape.go"))
	}
	if w.Text() != "secret\n" {
		t.Fatalf("typed text lost: %q", w.Text())
	}
}

// BIG-on-editor (OPEN QUESTION, nested): same as above for a nested missing
// path gone/sub/escape.go when gone appears as a symlink to outside.
// filestore.makeFolders (view/filestore/local.go:1060) opens gone via OpenDir
// (following the symlink to outside) and calls Mkdirat inside outside to create
// outside/sub and outside/sub/escape.go.
func TestZZNewFileR1MissingNestedFolderBecomesSymlinkOutsideRoot(t *testing.T) {
	root, w, s := newNF(t)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.nf("gone/sub/escape.go")
	s.typ("secret\n")
	if err := os.Symlink(outside, filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	s.tap("cmd-S")
	if onDisk(outside, "sub") || onDisk(outside, "sub/escape.go") {
		t.Fatalf("BIG-on-editor: makeFolders created subdir/file outside workspace root through symlinked folder: sub=%v file=%v", onDisk(outside, "sub"), onDisk(outside, "sub/escape.go"))
	}
	if w.Text() != "secret\n" {
		t.Fatalf("typed text lost: %q", w.Text())
	}
}

// BIG-on-editor (OPEN QUESTION, via CheckDisk): if a watch poll (CheckDisk)
// runs after the missing folder appears as a symlink to outside and before
// cmd-S, placeForLook (view/saveidentity.go:658) calls rebindWhy -> Local.Read
// -> resolve, following the symlink and binding d.at to outside. The subsequent
// cmd-S then sees a.Where(d.Path) == filestore.Same and writes outside/escape.go.
func TestZZNewFileR1MissingFolderBecomesSymlinkThenCheckDiskThenSave(t *testing.T) {
	root, w, s := newNF(t)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.nf("gone/escape.go")
	s.typ("secret\n")
	if err := os.Symlink(outside, filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk("gone/escape.go")
	s.settle()
	s.tap("cmd-S")
	if onDisk(outside, "escape.go") {
		t.Fatalf("BIG-on-editor: cmd-S wrote outside workspace root after CheckDisk rebound d.at through symlinked folder")
	}
}

// BIG-on-editor (clean new tab + replaced existing folder): even when pkg
// ALREADY existed when cmd-N opened pkg/l.go, if pkg is replaced by a symlink
// to outside while the new tab is still empty and CheckDisk (the 300ms poll)
// runs before the person types, placeForLook sees quietLocked==true and calls
// rebindWhy, silently rebinding d.at to outside. Subsequent typing and cmd-S
// write outside/l.go outside the workspace root.
func TestZZNewFileR1EmptyTabExistingFolderBecomesSymlinkThenCheckDiskThenSave(t *testing.T) {
	root, w, s := newNF(t)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.nf("pkg/l.go")
	if err := os.Rename(filepath.Join(root, "pkg"), filepath.Join(root, "pkg.old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk("pkg/l.go")
	s.settle()
	s.typ("secret\n")
	s.tap("cmd-S")
	if onDisk(outside, "l.go") {
		t.Fatalf("BIG-on-editor: cmd-S wrote outside workspace root after clean new tab silently followed replaced folder symlink")
	}
}
