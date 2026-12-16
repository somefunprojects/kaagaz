package serve

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// quickOpen is the person's quick open of name in win.
func (r *revmapWin) quickOpen(name string) {
	r.t.Helper()
	if !r.l.W.Run(r.sf, ui.CmdQuickOpen) {
		r.t.Fatal("no quick open")
	}
	r.until("the quick open list", func() bool { return !r.l.W.Busy() }) // the paths asked (Busy: files.asking)
	r.sf.Type(name)
	r.until("the quick open list filtered", func() bool { return !r.l.W.Busy() })
	r.key("enter")
	r.until(name+" shown", func() bool { return r.l.W.Summary().File == name })
}

// R124 (b), the lead's restatement at the ui hook of the reviewer's
// racing-feed click (TestZZRevOpenStartsFindingClickRefusedByRacingOpenFeed,
// dropped): in a window bound to openFunc on lookups fed from its own
// buffers, a person's own open of a Go file while another Go buffer is
// unsaved asks gopls nothing and runs no feed (counted at serve's hook, not
// at ui's); a click made then is answered, never refused "the unsaved text
// fed to gopls changed"; once every Go buffer is saved, the same own open
// asks once and the folder is ready.
func TestOpenWithGoUnsavedAsksNothing(t *testing.T) {
	for _, then := range []string{"click", "save"} {
		t.Run(then, func(t *testing.T) {
			r := openRig(t, front.ModeGopls, front.Options{}, openGoplsWithHit(t))
			win := revmapWindow(t, "a.go", map[string]string{"go.mod": afMod, "a.go": afUse, "b.go": afDef, "u.go": "package p\n\nvar U = 1\n"})
			win.l.W.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "b.go", "go.mod", "u.go"}, nil })
			ctl := ui.NewControl(win.l.W, wire.NewHub(nil))
			ws, err := workspace.Open(context.Background(), r.top)
			if err != nil {
				t.Fatal(err)
			}
			var feeds atomic.Int32
			f := &feed{bufs: ctl.Unsaved, ov: r.h, mode: r.h.ModeNow, root: ws.ID().Root}
			lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, r.h), r.h}, &lookupwire.FedTracker{}, func() (map[string]int64, uint64, []string) {
				feeds.Add(1)
				return f.update()
			})
			spy := &defSpy{Lookups: lk, ended: make(chan error, 4)}
			ctl.SetOpened(openFunc(spy, r.h, win.top, r.life))

			win.open("u.go") // the host's: asks nothing
			win.edit("1", "2")
			if len(win.unsaved()) != 1 {
				t.Fatalf("unsaved: %q", win.unsaved())
			}
			win.quickOpen("b.go")
			for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				win.frame()
			}
			if n, fed, st := spy.count(), feeds.Load(), r.count("start"); n != 0 || fed != 0 || st != 0 {
				t.Fatalf("an own open with u.go unsaved: %d questions, %d feeds, %d gopls starts; want none", n, fed, st)
			}
			switch then {
			case "click":
				v, _, err := defFastFunc(lk.(lookupwire.Fast), r.life)(context.Background(), warmReq)
				if err != nil || v.Changed || strings.Contains(v.Fallback, "changed while it answered") || hitsOf(v) != "b.go:3" {
					t.Fatalf("the click after the open: err %v changed %v fallback %q hits %q (want b.go:3)", err, v.Changed, v.Fallback, hitsOf(v))
				}
				if n := spy.count(); n != 0 {
					t.Fatalf("the open asked %d", n)
				}
			case "save":
				win.quickOpen("u.go") // own, still unsaved: asks nothing
				if !win.l.W.Run(win.sf, ui.CmdSave) {
					t.Fatal("no save")
				}
				win.until("u.go saved", func() bool { return len(win.unsaved()) == 0 })
				if n := spy.count(); n != 0 {
					t.Fatalf("an own open of unsaved u.go asked %d", n)
				}
				win.quickOpen("a.go")
				r.statusSeq(front.StatusReady)
				select {
				case err := <-spy.ended:
					if err != nil {
						t.Fatalf("the open's question: %v", err)
					}
				case <-time.After(15 * time.Second):
					t.Fatal("the open's question did not end")
				}
				if n := spy.count(); n != 1 {
					t.Fatalf("an own open with all saved asked %d, want 1", n)
				}
			}
		})
	}
}
