package ui

import (
	"path/filepath"
	"testing"
)

// BIG (Attack 1): namedThen (ui/workspace.go:842-870) only bypassed w.checks++
// when w.isLib(path) is true, leaving the underlying w.post(checks--) abort
// leak intact. For a library file inside the root named by its relative path
// (not yet memoized in w.ids, e.g. after addLib+Open(abs)), CheckDisk(rel)
// increments w.checks++ and posts w.checks-- via w.post (whose abort is a
// no-op). Calling Close() before the next frame drops/aborts that post,
// leaving w.checks == 1 and w.Loading() == true for good.
func TestZZLibOneWayReviewCheckDiskRelThenCloseLeaksChecks(t *testing.T) {
	libBody, _, _ := makeTwoHitGoFile("fmt")
	rel := ".toolchains/go/src/fmt/print.go"
	root, w, s := newLibNameLoopWorkspace(t, map[string]string{
		"a.go": defSrc,
		rel:    libBody,
	})
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if !w.addLib(abs, "fmt · go1.99.0") {
		t.Fatal("premise: addLib refused")
	}
	if err := w.Open(s.h, abs, nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs[abs] == nil {
		t.Fatalf("premise: library tab %q not open", abs)
	}

	w.CheckDisk(rel)
	w.Close()

	w.mu.Lock()
	checks := w.checks
	w.mu.Unlock()
	if checks != 0 || w.Loading() {
		t.Fatalf("after CheckDisk(%q) + Close(): w.checks=%d Loading=%v, want 0 and false", rel, checks, w.Loading())
	}
}

// BIG (Attack 1): The same namedThen leak affects any non-library file whose
// name is not yet memoized in w.ids (e.g. a workspace file not yet opened).
// CheckDisk("b.go") followed by Close() before a frame leaves w.checks == 1
// and w.Loading() == true for good.
func TestZZLibOneWayReviewCheckDiskNonLibThenCloseLeaksChecks(t *testing.T) {
	bBody, _, _ := makeTwoHitGoFile("b")
	_, w, _ := newLibNameLoopWorkspace(t, map[string]string{
		"a.go": defSrc,
		"b.go": bBody,
	})

	w.CheckDisk("b.go")
	w.Close()

	w.mu.Lock()
	checks := w.checks
	w.mu.Unlock()
	if checks != 0 || w.Loading() {
		t.Fatalf("after CheckDisk(\"b.go\") + Close(): w.checks=%d Loading=%v, want 0 and false", checks, w.Loading())
	}
}

// BIG (Attack 1): On a live (non-closed) workspace, if the close gate shuts
// while namedThen's w.post job is queued (e.g. MayClose / Sleep check decided),
// drain() calls j.abort() (a no-op on w.post) and drops the job without
// decrementing w.checks. If the gate resets (or before Close), w.Busy() stays
// true forever even though no work is running.
func TestZZLibOneWayReviewCheckDiskGateShutSticksBusy(t *testing.T) {
	libBody, _, _ := makeTwoHitGoFile("fmt")
	rel := ".toolchains/go/src/fmt/print.go"
	root, w, s := newLibNameLoopWorkspace(t, map[string]string{
		"a.go": defSrc,
		rel:    libBody,
	})
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if !w.addLib(abs, "fmt · go1.99.0") {
		t.Fatal("premise: addLib refused")
	}

	w.CheckDisk(rel)
	w.bg.Wait() // naming goroutine finished and queued its w.post job
	if !w.Queued() {
		t.Fatal("premise: namedThen post not queued")
	}

	if !w.gate.Check(func() bool { return true }) {
		t.Fatal("premise: close gate did not shut")
	}
	s.frame()
	w.gate.Reset()
	s.frame()

	w.mu.Lock()
	checks := w.checks
	w.mu.Unlock()
	if checks != 0 || w.Busy() {
		t.Fatalf("workspace stuck busy after gate-aborted CheckDisk(%q): w.checks=%d Busy=%v", rel, checks, w.Busy())
	}
}

// BIG (Attack 1): recheck (ui/workspace.go:1252-1278) guards w.isLib(r) inside
// w.post on the UI goroutine instead of before posting (and w.post has a no-op
// abort). When a workspace tab w.tabs[rel] is open and addLib(abs) was called,
// Open(abs) triggers recheck(rel), which resolves abs != rel and posts
// `defer w.rechecks.Add(-1)`. If the close gate aborts that post (or Close()
// runs before the frame), w.rechecks stays 1 forever and Busy() stays true.
func TestZZLibOneWayReviewRecheckLibGateShutSticksBusy(t *testing.T) {
	libBody, _, _ := makeTwoHitGoFile("fmt")
	rel := ".toolchains/go/src/fmt/print.go"
	root, w, s := newLibNameLoopWorkspace(t, map[string]string{
		"a.go": defSrc,
		rel:    libBody,
	})
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := w.Open(s.h, rel, nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if !w.addLib(abs, "fmt · go1.99.0") {
		t.Fatal("premise: addLib refused")
	}

	if err := w.Open(s.h, abs, nil); err != nil {
		t.Fatal(err)
	}
	w.loaders.Wait() // recheck loader finished and queued its w.post job
	if !w.Queued() {
		t.Fatal("premise: recheck post not queued")
	}

	if !w.gate.Check(func() bool { return true }) {
		t.Fatal("premise: close gate did not shut")
	}
	s.frame()
	w.gate.Reset()
	s.frame()

	if n := w.rechecks.Load(); n != 0 || w.Busy() {
		t.Fatalf("workspace stuck busy after gate-aborted recheck(%q): w.rechecks=%d Busy=%v", rel, n, w.Busy())
	}
}
