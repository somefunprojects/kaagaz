package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// libFiles are the files outside the workspace that a lookup's answer
// named under its gopls's GOROOT or GOMODCACHE (wire.LookupHit.Lib): the
// one named exception to "every file is the workspace's" (R75 #6,
// amended 2026-12-02). Each is keyed by its real path, which is also its
// tab's name (no workspace name is absolute), and opens read-only. Only
// an exact path an answer gave is one: no other spelling, no "..". Kept
// for the workspace's life: a tab of one keeps working after gopls stops.
type libFiles struct {
	mu sync.Mutex
	m  map[string]string // real path → where it is from ("net/http · go1.25.1")
}

// libOK reports whether outside files may open here at all: only on this
// machine's disk through the plain local store (no Root of its own), so a
// host's own Store never gets a name outside Root, and remote never.
func (w *Workspace) libOK() bool {
	if w.ids == nil {
		return false
	}
	switch s := w.cfg.Store.(type) {
	case filestore.Local:
		return s.Root == ""
	case *filestore.Local:
		return s != nil && s.Root == ""
	}
	return false
}

// addLib records p (a real path an answer named, under its gopls's
// roots) as an outside file that may open, from where.
func (w *Workspace) addLib(p, where string) bool {
	if !w.libOK() || where == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return false
	}
	w.libs.mu.Lock()
	defer w.libs.mu.Unlock()
	if w.libs.m == nil {
		w.libs.m = map[string]string{}
	}
	w.libs.m[p] = where
	return true
}

// lib is where p is from if it is an outside file that may open (addLib):
// p exactly as the answer gave it.
func (w *Workspace) lib(p string) (string, bool) {
	if !filepath.IsAbs(p) {
		return "", false
	}
	w.libs.mu.Lock()
	defer w.libs.mu.Unlock()
	where, ok := w.libs.m[p]
	return where, ok
}

// isLib reports whether name is an outside file's (a tab key, an excerpt's
// path): no edit, save, comment, review, marks, session or quick open.
func (w *Workspace) isLib(name string) bool {
	_, ok := w.lib(name)
	return ok
}

// libReadOnly is the read-only reason an outside file's document carries
// (view.Document.SetFixed): the status strip's word.
const libReadOnly = "read-only"

// pathText is how a line of text names file name: its workspace name, or
// for an outside file its import-path directory and base
// ("net/http/client.go"), never the long absolute path.
func (w *Workspace) pathText(name string) string {
	where, ok := w.lib(name)
	if !ok {
		return name
	}
	dir, _, _ := strings.Cut(where, " · ")
	return dir + "/" + filepath.Base(name)
}

// libStill checks, at every read of outside file p, that p still names
// itself: its real path is p (no part of it swapped for a link since the
// answer, which could lead out of GOROOT and GOMODCACHE: p lay under one
// by whole components, with no link, when the answer named it) and a
// regular file.
func libStill(p string) error {
	real, err := diskguard.EvalSymlinks(p)
	if err != nil {
		return err
	}
	if real != p {
		return fmt.Errorf("%s now leads elsewhere: outside files open only where a lookup found them", filepath.Base(p))
	}
	fi, err := diskguard.Stat(real)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", filepath.Base(p))
	}
	return nil
}
