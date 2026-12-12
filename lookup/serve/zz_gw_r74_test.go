package serve

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// Attack on the R74 skip list: even with the index never answering at a
// position, gopls still returns disk-counted line/col positions for clean
// files, so the R74/calib column, BOM, invalid-UTF-8, changed-on-disk, and
// painted-refusal guarantees remain reachable through gopls (and workspace
// symbols / show refs / hooks keep R74).
func TestZZGWR74CleanFileGoplsStillEnforcesCalibAndRefusal(t *testing.T) {
	// 1. Clean file with Latin-1 invalid UTF-8 before Helper: gopls returns
	// disk column; ui must refuse with "not shown: not UTF-8", not jump to wrong col.
	c := calibWindow(t, "", "a.go", map[string]string{
		"go.mod": "module p\n",
		"a.go":   "package p\n\nvar u = Helper\n",
		"b.go":   "package p\n\nvar /* r\xe9sum\xe9 */ ab, Helper = 1, 2\n",
	})
	ws, err := workspace.Open(context.Background(), c.top)
	if err != nil {
		t.Fatal(err)
	}
	bSrc := c.text["b.go"]
	col := strings.Index(bSrc[strings.Index(bSrc, "var /*"):], "Helper") + 1
	ls := &fakels.LS{Any: &fakels.Reply{Answer: lookup.Answer{
		Locs:  []lookup.Loc{{Path: filepath.Join(c.top, "b.go"), Line: 3, Col: col}},
		Build: "darwin/arm64",
	}}}
	ctl := ui.NewControl(c.l.W, wire.NewHub(nil))
	f := &feed{bufs: ctl.Unsaved, ov: &fakeOv{}, root: c.top}
	l := lookupwire.New(lookup.New(ws, ls), f.sync)
	c.l.W.SetDef(defFunc(l))

	msg := c.define(strings.Index(c.text["a.go"], "= Helper") + 3)
	if msg != "not shown: not UTF-8" || c.l.W.Summary().File != "a.go" {
		t.Fatalf("Latin-1 clean target via gopls: file=%q msg=%q", c.l.W.Summary().File, msg)
	}

	// 2. Clean file modified on disk between gopls answer and landing, and
	// refusal painted on screen at 120 cols.
	r := revmapWindow(t, "a.go", map[string]string{
		"go.mod": "module p\n",
		"a.go":   "package p\n\nvar u = Helper\n",
		"b.go":   "package p\n\nfunc Helper() {}\n",
	})
	ws2, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	ls2 := &fakels.LS{Any: &fakels.Reply{Answer: lookup.Answer{
		Locs:  []lookup.Loc{{Path: filepath.Join(r.top, "b.go"), Line: 3, Col: 6}},
		Build: "darwin/arm64",
	}}}
	ctl2 := ui.NewControl(r.l.W, wire.NewHub(nil))
	f2 := &feed{bufs: ctl2.Unsaved, ov: &fakeOv{}, root: r.top}
	l2 := lookupwire.New(lookup.New(ws2, ls2), f2.sync)
	r.l.W.SetDef(func(ctx context.Context, q ui.DefRequest) (wire.LookupResult, error) {
		v, err := l2.DefAt(ctx, q.Path, q.Line, q.Col, q.Name)
		if r.release != nil {
			r.answered <- struct{}{}
			<-r.release
		}
		return v, err
	})
	r.hold()
	r.ask("= Helper")
	r.disk("b.go", "package p\n/*\nfunc Helper() {}\n*/\n")
	m := r.land()
	if m != "not shown: changed" || r.l.W.Summary().File != "a.go" {
		t.Fatalf("disk changed before gopls landing: file=%q msg=%q", r.l.W.Summary().File, m)
	}
	if scr := r.screen(); !strings.Contains(scr, "not shown") {
		t.Fatalf("refusal %q not painted on screen:\n%s", m, scr)
	}

	// 3. ShowRefs (Hits: true) into an unsaved file still enforces R74.
	r3 := revmapWindow(t, "a.go", map[string]string{
		"go.mod": "module p\n",
		"a.go":   "package p\n\nfunc Helper() {}\n",
	})
	r3.edit("func Helper", "func Other")
	ctl3 := ui.NewControl(r3.l.W, wire.NewHub(nil))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := ctl3.Show(ctx, wire.ShowRequest{
			Kind: wire.ShowRefs,
			Refs: []wire.Ref{{Path: "a.go", Lines: &wire.LineRange{From: 3, To: 3}}},
			Hits: true,
		})
		done <- err
	}()
	r3.until("ShowRefs", func() bool {
		select {
		case err = <-done:
			return true
		default:
			return false
		}
	})
	if err == nil || !strings.Contains(err.Error(), "unsaved") {
		t.Fatalf("ShowRefs(Hits: true) on unsaved file did not refuse per R74: err=%v", err)
	}
}
