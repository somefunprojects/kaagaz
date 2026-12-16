package serve

import (
	"context"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// The restart guard (lookup/front DECISIONS, "A gopls that crashes again
// and again"), through the editor's lookups on the watchdog's rig: the
// watchdog's kill of a gopls that stopped reading is a crash; the next
// click starts a fresh gopls at once; a kill -9 of that one before it
// answers is the second crash with no answer between, so for 3 s
// (failBackoff) no gopls starts: a click hears "gopls crashed", Search
// answers from the index in gopls mode, Def by name answers from the index,
// the status says failed; after the wait a click gets a fresh gopls's
// answer. The checks inside the wait are made only while it lasts by the
// clock (a loaded machine skips them, never fails them); run alone in
// scripts/check.serial so they are made.
func TestRestartGuardWatchdogThenKillWaits(t *testing.T) {
	was := goplsclient.WriteStall
	goplsclient.WriteStall = time.Second // the watchdog's test budget (30 s in the product)
	t.Cleanup(func() { goplsclient.WriteStall = was })
	big := hoverSrc + strings.Repeat("// "+strings.Repeat("x", 60)+"\n", 6000) // ~380 KB: past the pipe
	r := newZZWDRig(t, map[string]string{"go.mod": afMod, "a.go": hoverSrc, "big.go": big})
	e := r.newEditor("a.go", Options{})
	pid := func() string { b, _ := os.ReadFile(r.pidf); return strings.TrimSpace(string(b)) }
	alive := func(p string) bool { n, _ := strconv.Atoi(p); return n > 0 && syscall.Kill(n, 0) == nil }
	gone := func(what, p string) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); alive(p); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: gopls %s alive after 20 s", what, p)
			}
		}
	}
	click := func(what string) (wire.LookupResult, error) {
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		v, err := e.at(c, "a.go", 6, 9, "Hello")
		t.Logf("%s: err=%v fallback=%q layer=%q groups=%d status=%q", what, err, v.Fallback, v.Layer, len(v.Groups), e.h.Status())
		return v, err
	}
	if v, err := click("warm"); err != nil || v.Layer != wire.LayerGopls {
		t.Fatalf("warm click: %v, layer %q", err, v.Layer)
	}

	// Crash 1, the watchdog's: gopls stops reading, the feed's write of a
	// large unsaved buffer hangs, the watchdog kills it. Its answers are
	// held, so no question is answered from here to crash 2.
	pid1 := pid()
	r.touch(r.hold, true)
	defs := r.count("textDocument/definition")
	e.setExtra(ui.Unsaved{Path: "big.go", Text: snap(strings.Replace(big, "hi.", "e2.", 1))})
	r.touch(r.pause, true)
	done := make(chan struct{})
	go func() { defer close(done); _, _ = click("click held; its feed hung, then its gopls killed") }()
	gone("the watchdog", pid1)
	r.touch(r.pause, false) // before the restart at once reads its initialize
	e.setExtra()

	// The click's retry starts a fresh gopls at once (one crash); its
	// question is held in gopls and the gopls killed before it answers:
	// crash 2.
	for end := time.Now().Add(20 * time.Second); r.count("textDocument/definition") == defs || pid() == pid1; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no fresh gopls asked in 20 s after one crash (pid %s, was %s)", pid(), pid1)
		}
	}
	pid2 := pid()
	t2 := time.Now() // before crash 2: the wait lasts at least until t2 + 3 s (the checks' clock)
	n2, _ := strconv.Atoi(pid2)
	_ = syscall.Kill(n2, syscall.SIGKILL)
	gone("kill -9", pid2)
	<-done
	t3 := time.Now() // after crash 2 was heard (the click returned): the wait ends by t3 + 3 s
	r.touch(r.hold, false)
	inits := r.count("initialize")

	wait := 3 * time.Second // failBackoff
	in := func() bool { return time.Since(t2) < wait }
	skipped := 0
	check := func(ok bool, f string, a ...any) {
		t.Helper()
		switch {
		case ok:
		case in():
			t.Errorf(f, a...)
		default:
			skipped++
			t.Logf("past the wait (load), not checked: "+f, a...)
		}
	}
	hits := func(v wire.LookupResult) int {
		n := 0
		for _, g := range v.Groups {
			n += len(g.Hits)
		}
		return n
	}
	v, err := click("click during the wait")
	check(err == nil && v.Fallback == "gopls crashed", "a click during the wait: err=%v fallback=%q, want \"gopls crashed\"", err, v.Fallback)
	check(r.count("initialize") == inits, "the click during the wait started %d gopls", r.count("initialize")-inits)
	c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	s, err := e.lk.Search(c, wire.SearchRequest{Pattern: "Hello"})
	cancel()
	check(err == nil && s.Layer == wire.LayerIndex && hits(s) > 0, "Search during the wait (gopls mode): err=%v layer=%q hits=%d, want the index's hits", err, s.Layer, hits(s))
	// By name: Hello is declared in a.go and again in big.go (hoverSrc
	// repeated), so the name is the index's to answer whatever gopls does.
	c, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	d, err := e.lk.Def(c, wire.SymbolRequest{Name: "Hello", BudgetMS: 1500})
	cancel()
	t.Logf("Def by name during the wait: err=%v layer=%q fallback=%q hits=%d", err, d.Layer, d.Fallback, hits(d))
	check(err == nil && d.Layer == wire.LayerIndex && hits(d) > 0, "Def by name during the wait: err=%v layer=%q hits=%d, want the index's hits", err, d.Layer, hits(d))
	check(e.h.Status() == front.StatusFailed, "status during the wait %q, want %q", e.h.Status(), front.StatusFailed)
	check(r.count("initialize") == inits, "%d gopls started during the wait", r.count("initialize")-inits)
	if skipped > 0 {
		t.Logf("%d checks past the wait not made", skipped)
	}

	time.Sleep(time.Until(t3.Add(wait)))
	v, err = click("click after the wait")
	if err != nil || v.Layer != wire.LayerGopls || pid() == pid2 || !alive(pid()) {
		t.Fatalf("a click after the wait: err=%v layer=%q; pid %s (was %s): want a fresh gopls's answer", err, v.Layer, pid(), pid2)
	}
	if n := r.count("initialize"); n != inits+1 {
		t.Errorf("%d gopls started after the wait, want 1", n-inits)
	}
}
