package ui

import (
	"testing"
)

// A host that cannot watch calls CheckDisk for files an agent touched,
// possibly per keystroke. A CheckDisk on a file in the review whose disk
// bytes did not change must not cost a full review reload: nothing on the
// screen can change.
func TestZZCdkUnchangedFileCheckDiskDoesNotReloadReview(t *testing.T) {
	baseA := "package main\n\nfunc A() int { return 1 }\n"
	v1A := "package main\n\nfunc A() int { return 2 }\n"
	st := newCheckDiskGateStore("", false)
	r := newCheckDiskRig(t, map[string]string{"a.go": baseA}, map[string]string{"a.go": v1A}, st)
	r.pumpUntil("initial review settled with a.go tab", func() bool {
		return r.w.tabs["a.go"] != nil && !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding()
	})
	for range 5 {
		r.frame()
	}
	before := r.w.ReviewLoads()
	for range 10 { // ten notices, no byte changed
		r.w.CheckDisk("a.go")
		r.pumpUntil("check drained", func() bool { return !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding() })
	}
	for range 5 {
		r.frame()
	}
	if got := r.w.ReviewLoads(); got != before {
		t.Fatalf("ten CheckDisk calls on an unchanged file reloaded the review %d times (loads %d->%d)", got-before, before, got)
	}
}
