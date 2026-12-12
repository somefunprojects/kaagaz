package ui

import (
	"strings"
	"testing"
)

// Q4: the write and its CheckDisk come while the review's first load has
// read the tree but not landed (rv.load is still nil, no tab, no flight).
// CheckDisk is ignored then; the review must still end showing the file's
// current bytes, not a stale copy marked changed on disk.
func TestZZCdkCheckDiskWhileFirstLoadUnlanded(t *testing.T) {
	baseA := "package main\n\nfunc A() int { return 1 }\n"
	v1A := "package main\n\nfunc A() int { return 2 }\n"
	v2A := "package main\n\nfunc A() int { return 333 }\n"
	in, gate := make(chan struct{}, 8), make(chan struct{})
	was := testHookTreeRead
	first := true
	testHookTreeRead = func() {
		if first {
			first = false
			in <- struct{}{}
			<-gate
		}
	}
	opened := false
	defer func() {
		testHookTreeRead = was
		if !opened {
			close(gate)
		}
	}()
	st := newCheckDiskGateStore("", false)
	r := newCheckDiskRig(t, map[string]string{"a.go": baseA}, map[string]string{"a.go": v1A}, st)
	r.pumpUntilChan("first load read the tree", in)
	if r.w.rv.load != nil || r.w.tabs["a.go"] != nil {
		t.Fatal("premise: the review has not landed and a.go is not open")
	}
	r.writeFile("a.go", v2A)
	r.w.CheckDisk("a.go")
	opened = true
	close(gate)
	r.pumpUntil("review settled", func() bool {
		return r.w.ReviewLoads() > 0 && r.w.tabs["a.go"] != nil && !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding()
	})
	// give any later look (tree look, poll) its chance: up to pumpUntil's bound
	r.pumpUntil("review shows the current bytes", func() bool {
		d := r.w.CodeDump()
		return !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding() &&
			strings.Contains(d, "return 333") && !strings.Contains(d, "changed on disk")
	})
	dump := r.w.CodeDump()
	if !strings.Contains(dump, "return 333") || strings.Contains(dump, "changed on disk") {
		t.Fatalf("review stuck on the first load's bytes after write+CheckDisk during that load:\n%s", dump)
	}
}
