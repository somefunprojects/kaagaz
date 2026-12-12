package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// SMALL (Q3): namedThen (ui/workspace.go:836-844) checks w.ids.Lookup(path)
// without checking w.isLib(path). For a lib path inside w.cfg.Root whose
// relative name was memoized in w.ids (e.g. from an earlier open/close or walk),
// namedThen on the UI goroutine returns rel, disagreeing with wsBuffers.Name,
// w.rel, w.relDisk, and off-UI namedThen (which all return abs). As a result,
// w.CheckDisk(abs) on the UI goroutine looks up w.tabs[rel] (nil) and silently
// drops the disk check for an open lib tab w.tabs[abs].
func TestZZLibLoopReviewNamedThenDisagreesWithName(t *testing.T) {
	libBody, _, _ := makeTwoHitGoFile("fmt")
	rel := ".toolchains/go/src/fmt/print.go"
	root, w, s := newLibNameLoopWorkspace(t, map[string]string{
		"a.go": defSrc,
		rel:    libBody,
	})
	abs := filepath.Join(root, filepath.FromSlash(rel))

	// Open and close rel so w.ids memoizes rel.
	if err := w.Open(s.h, rel, nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.CloseFile(s.h, rel); err != nil {
		t.Fatal(err)
	}
	s.settle()

	// Accept abs via addLib and open it as a lib tab keyed by abs.
	if !w.addLib(abs, "fmt · go1.99.0") {
		t.Fatal("premise: addLib refused")
	}
	if err := w.Open(s.h, abs, nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs[abs] == nil || w.tabs[rel] != nil {
		t.Fatalf("premise: want only w.tabs[abs], got tabs[abs]=%v tabs[rel]=%v", w.tabs[abs] != nil, w.tabs[rel] != nil)
	}

	// Compare wsBuffers.Name(abs) and w.namedThen(abs, ...) on the UI goroutine.
	bufs := w.newBuffers(func() {})
	var gotBufName, gotNamedThen string
	var errBuf, errNamed error
	leave := w.EnterUI()
	gotBufName, errBuf = bufs.Name(abs)
	w.namedThen(abs, func(n string, err error) {
		gotNamedThen, errNamed = n, err
	})
	leave()
	s.settle()
	if errBuf != nil || errNamed != nil {
		t.Fatalf("unexpected errors: buf=%v named=%v", errBuf, errNamed)
	}

	// Modify abs on disk and call CheckDisk(abs) on the UI goroutine.
	if err := os.WriteFile(abs, []byte(strings.ReplaceAll(libBody, "First", "Changed")), 0o644); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk(abs)
	s.settle()
	st, why := w.tabs[abs].doc.Status()

	if gotBufName != gotNamedThen || st != view.SaveDiskChanged {
		t.Fatalf("namedThen disagreed with wsBuffers.Name and missed CheckDisk on open lib tab: wsBuffers.Name=%q namedThen=%q status=(%v, %q)",
			gotBufName, gotNamedThen, st, why)
	}
}

// SMALL (Q3): Because namedThen (ui/workspace.go:836-856) does not short-circuit
// w.isLib(path), calling CheckDisk(libPath) on the UI goroutine for an outside
// lib file increments w.checks++ and posts w.checks-- via w.post. If w.Close()
// runs before a frame drains that posted job, w.post (ui/workspace.go:2183-2187)
// drops or no-op-aborts it, leaving w.checks > 0 permanently after Close.
func TestZZLibLoopReviewNamedThenCloseLeaksChecks(t *testing.T) {
	libBody, _, _ := makeTwoHitGoFile("http")
	_, w, _ := newLibNameLoopWorkspace(t, map[string]string{"a.go": defSrc})

	extDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	libPath := filepath.Join(extDir, "client.go")
	if err := os.WriteFile(libPath, []byte(libBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if !w.addLib(libPath, "net/http · go1.99.0") {
		t.Fatal("premise: addLib refused")
	}

	w.CheckDisk(libPath)
	w.Close()

	w.mu.Lock()
	checks := w.checks
	w.mu.Unlock()
	if checks != 0 {
		t.Fatalf("w.checks = %d after CheckDisk(libPath) + Close(), want 0", checks)
	}
}
