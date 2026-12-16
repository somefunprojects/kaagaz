package serve

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// The gopls watchdog (goplsclient DECISIONS, "Watchdog"; the front's
// ruling of 12-15): a gopls that stopped reading its stdin is killed within
// the write budget, exactly as a crash ends it. Two editors share the
// folder's one gopls. Under a stall, and under a kill -9 at the same point
// (the feed's large write hung in gopls's pipe, every question below in
// flight), each caller must hear the same, and afterwards: search answers
// in gopls and index mode, def by name answers, the folder drop behind a
// mode change returns, and later clicks of both editors get one fresh
// gopls's answer.
func TestZZWatchdogStallIsACrash(t *testing.T) {
	heard := map[string]map[string]string{}
	for _, how := range []string{"stall", "kill-9"} {
		t.Run(how, func(t *testing.T) { heard[how] = zzWatchdogRun(t, how) })
	}
	st, kl := heard["stall"], heard["kill-9"]
	if st == nil || kl == nil {
		return
	}
	var names []string
	for k := range kl {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		t.Logf("%s: %s", k, kl[k])
		if st[k] != kl[k] {
			t.Errorf("%s: a stall gives %q, a kill -9 at the same point %q", k, st[k], kl[k])
		}
	}
}

func zzWatchdogRun(t *testing.T, how string) map[string]string {
	loadbudget.Watch(t)
	was := goplsclient.WriteStall
	goplsclient.WriteStall = time.Second // the test's budget (30 s in the product)
	t.Cleanup(func() { goplsclient.WriteStall = was })
	big := hoverSrc + strings.Repeat("// "+strings.Repeat("x", 60)+"\n", 6000) // ~380 KB: past the pipe
	r := newZZWDRig(t, map[string]string{"go.mod": afMod, "a.go": hoverSrc, "big.go": big})
	e1 := r.newEditor("a.go", Options{})
	e2 := r.newEditor("a.go", Options{})
	for _, e := range []*zzWDEditor{e1, e2} { // warm: gopls loaded, both editors fed
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_, err := e.at(ctx, "a.go", 6, 9, "Hello")
		cancel()
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := r.count("initialize"); n != 1 {
		t.Fatalf("two editors on one folder started %d gopls, want 1", n)
	}
	unsaved := func() []ui.Unsaved { e1.mu.Lock(); defer e1.mu.Unlock(); return append(e1.ctl.Unsaved(), e1.extra...) }
	_, _, _, rename, _, err := lookupsAll(r.root, "", unsaved, Options{})
	if err != nil {
		t.Fatal(err)
	}
	pid := func() string { b, _ := os.ReadFile(r.pidf); return strings.TrimSpace(string(b)) }
	alive := func(p string) bool { n, _ := strconv.Atoi(p); return n > 0 && syscall.Kill(n, 0) == nil }
	pid0 := pid()

	var mu sync.Mutex
	heard := map[string]string{}
	say := func(k, f string, a ...any) { mu.Lock(); defer mu.Unlock(); heard[k] = fmt.Sprintf(f, a...) }
	short := func(v wire.LookupResult, err error) string {
		return fmt.Sprintf("err=%v timedOut=%v fallback=%q layer=%q groups=%d", err, v.TimedOut, v.Fallback, v.Layer, len(v.Groups))
	}
	var wg sync.WaitGroup
	gox := func(fn func()) { wg.Add(1); go func() { defer wg.Done(); fn() }() }
	within := func(d time.Duration) (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), d)
	}

	r.touch(r.hold, true) // gopls holds its definition and rename answers: questions stay in flight
	e1.setExtra(ui.Unsaved{Path: "big.go", Text: snap(strings.Replace(big, "hi.", "e2.", 1))})
	r.touch(r.pause, true) // gopls stops reading stdin: the feed's write of big.go hangs in the pipe
	gox(func() {
		c, cancel := within(20 * time.Second)
		defer cancel()
		v, err := e1.at(c, "a.go", 6, 9, "Hello")
		say("e1 cmd-click in flight", "%s", short(v, err))
	})
	e1.pumpUntil("the click's feed hung", 10*time.Second, zzWDFeedHung)
	t0 := time.Now() // the measured interval: from the feed's write seen hung to gopls gone
	gox(func() {
		c, cancel := within(10 * time.Second)
		defer cancel()
		v, err := e1.lk.Search(c, wire.SearchRequest{Pattern: "Hello"})
		say("e1 Search", "%s", short(v, err))
	})
	gox(func() {
		c, cancel := within(10 * time.Second)
		defer cancel()
		at := e1.lk.(interface {
			At(context.Context, lookup.Kind, string, int, int, string) (wire.LookupResult, error)
		})
		v, err := at.At(c, lookup.KindRefs, "a.go", 6, 9, "Hello")
		say("e1 Refs at a position", "%s", short(v, err))
	})
	gox(func() {
		c, cancel := within(10 * time.Second)
		defer cancel()
		v, err := e1.lk.Def(c, wire.SymbolRequest{Name: "Hello", BudgetMS: 8000})
		say("e1 Def by name", "%s", short(v, err))
	})
	gox(func() {
		c, cancel := within(10 * time.Second)
		defer cancel()
		res, err := rename(c, ui.RenameRequest{Path: "a.go", Line: 4, Col: 6, NewName: "Hi"})
		if err != nil && strings.Contains(err.Error(), "saved state differs from gopls") {
			say("rename", "answered or refused as not yet fed") // a kill -9 alone gives either (2 in 30 runs): the fresh gopls's feed races it
			return
		}
		if err == nil && len(res.Files) == 1 {
			say("rename", "answered or refused as not yet fed")
			return
		}
		say("rename", "err=%v edits=%d", err, len(res.Files))
	})
	gox(func() {
		c, cancel := within(10 * time.Second)
		defer cancel()
		hv := hoverFunc(e1.lk.(lookupwire.Lookups), func() []ui.Unsaved { return nil })
		text, why, err := hv(c, ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello", Seen: filestore.Hash(sha256.Sum256([]byte(hoverSrc)))})
		if why == "gopls not running" { // a kill -9 alone gives either, by when the front noticed (seen in a run)
			why = "gopls crashed"
		}
		say("hover", "text=%q why=%q err=%v", text, why, err)
	})
	gox(func() {
		c, cancel := within(10 * time.Second)
		defer cancel()
		v, err := e2.lk.Search(c, wire.SearchRequest{Pattern: "Hello"})
		say("e2 Search", "%s", short(v, err))
	})
	if how == "kill-9" {
		time.Sleep(time.Until(t0.Add(goplsclient.WriteStall))) // about where the watchdog fires (its write began just before t0)
		n, _ := strconv.Atoi(pid0)
		_ = syscall.Kill(n, syscall.SIGKILL)
	}
	limit := loadbudget.Budget(3 * time.Second) // WriteStall (1 s) and room for the kill to land
	for alive(pid0) && time.Since(t0) < limit {
		time.Sleep(5 * time.Millisecond)
	}
	if alive(pid0) {
		t.Errorf("gopls %s still alive %v after its write was seen hung (past %v; WriteStall %v)", pid0, time.Since(t0), limit, goplsclient.WriteStall)
	}
	r.touch(r.pause, false)
	r.touch(r.hold, false)
	wg.Wait()
	e1.setExtra()

	modeDone := make(chan struct{})
	go func() { e1.h.SetMode(front.ModeIndex); close(modeDone) }()
	select {
	case <-modeDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("the mode change to index (the folder's drop) did not return in 5 s")
	}
	c, cancel := within(5 * time.Second)
	v, err := e1.lk.Search(c, wire.SearchRequest{Pattern: "Hello"})
	cancel()
	if err != nil || len(v.Groups) == 0 {
		t.Errorf("Search in index mode after the kill: %s", short(v, err))
	}
	e1.h.SetMode(front.ModeGopls)
	for _, e := range []*zzWDEditor{e1, e2} {
		c, cancel := within(15 * time.Second)
		v, err := e.at(c, "a.go", 6, 9, "Hello")
		cancel()
		if err != nil || v.Layer != wire.LayerGopls || len(v.Groups) == 0 {
			t.Errorf("a later click after the kill: %s; want gopls's answer", short(v, err))
		}
	}
	if p := pid(); p == pid0 || !alive(p) {
		t.Errorf("gopls after the kill: pid %s (was %s), alive %v: want a fresh one", p, pid0, alive(p))
	}
	if n := r.count("initialize"); n != 2 {
		t.Errorf("gopls started %d times for two editors on one folder, want 2 (one restart)", n)
	}
	c, cancel = within(5 * time.Second)
	v, err = e2.lk.Search(c, wire.SearchRequest{Pattern: "Hello"})
	cancel()
	if err != nil || len(v.Groups) == 0 {
		t.Errorf("Search in gopls mode after the kill: %s", short(v, err))
	}
	return heard
}
