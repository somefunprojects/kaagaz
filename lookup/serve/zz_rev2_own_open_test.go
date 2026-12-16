package serve

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// Attack 3 (BIG): when go.mod or go.work is unsaved (no .go buffer unsaved),
// ui's goUnsaved() returns false, so a person's own open of b.go tells
// openFunc, which runs DefAt -> feed.update() -> front.Open(go.mod/go.work).
// That feeds the unsaved module file to gopls, raising the feed generation
// (racing a click) and leaving an overlay open in gopls so hover stays silent
// "unsaved buffer" even after go.mod/go.work is saved.
func TestZZRev2OwnOpenGoModOrGoWorkUnsavedFeedsGopls(t *testing.T) {
	for _, modFile := range []string{"go.mod", "go.work"} {
		t.Run(modFile, func(t *testing.T) {
			files := map[string]string{
				"go.mod": afMod,
				"a.go":   hoverSrc,
				"b.go":   afDef,
			}
			if modFile == "go.work" {
				files["go.work"] = "go 1.21\n\nuse .\n"
			}
			r := openRig(t, front.ModeGopls, front.Options{}, openGoplsWithHit(t))
			// Also ensure go.work exists in r.top if testing go.work
			if modFile == "go.work" {
				if err := os.WriteFile(filepath.Join(r.top, "go.work"), []byte(files["go.work"]), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(r.top, "a.go"), []byte(hoverSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			win := revmapWindow(t, "a.go", files)
			win.l.W.SetPaths(func(context.Context, bool) ([]string, error) {
				out := []string{"a.go", "b.go", "go.mod"}
				if modFile == "go.work" {
					out = append(out, "go.work")
				}
				return out, nil
			})
			ctl := ui.NewControl(win.l.W, wire.NewHub(nil))
			ws, err := workspace.Open(context.Background(), r.top)
			if err != nil {
				t.Fatal(err)
			}
			var feeds atomic.Int32
			f := &feed{bufs: ctl.Unsaved, ov: r.h, mode: r.h.ModeNow, root: ws.ID().Root}
			tr := &lookupwire.FedTracker{}
			lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, r.h), r.h}, tr, func() (map[string]int64, uint64, []string) {
				feeds.Add(1)
				return f.update()
			})
			spy := &defSpy{Lookups: lk, ended: make(chan error, 4)}
			ctl.SetOpened(openFunc(spy, r.h, win.top, r.life))

			// Edit go.mod / go.work (leaving all .go files clean).
			win.open(modFile)
			win.edit("1.21", "1.22")
			if len(win.unsaved()) != 1 {
				t.Fatalf("unsaved=%q, want 1", win.unsaved())
			}

			// Person's own open of b.go while go.mod / go.work is unsaved.
			win.quickOpen("b.go")
			r.quiet("own open with "+modFile+" unsaved", 0)
			if n, fed := spy.count(), feeds.Load(); n != 0 || fed != 0 {
				t.Fatalf("own open with %s unsaved: %d DefAt, %d feeds, HoverReady=%q; want 0", modFile, n, fed, r.h.HoverReady())
			}
		})
	}
}

// Attack 3 (BIG, observable impact): saving go.mod after a person's own open
// of b.go (while go.mod was unsaved) leaves hover silent "unsaved buffer"
// because openFunc fed go.mod's overlay and Late's hoverFunc never closes it.
func TestZZRev2OwnOpenGoModUnsavedBreaksHoverAfterSave(t *testing.T) {
	files := map[string]string{
		"go.mod": afMod,
		"a.go":   hoverSrc,
		"b.go":   afDef,
	}
	top := gwr3Repo(t, files)
	dir := t.TempDir()
	bin := heldGopls(t, filepath.Join(dir, "log"), filepath.Join(dir, "hold"))
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: bin})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(c)
	})
	h := fr.Handle(ws.ID().Root, front.ModeGopls, nil)
	t.Cleanup(h.Release)

	win := revmapWindow(t, "a.go", files)
	win.l.W.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "b.go", "go.mod"}, nil })
	ctl := ui.NewControl(win.l.W, wire.NewHub(nil))
	f := &feed{bufs: ctl.Unsaved, ov: h, mode: h.ModeNow, root: ws.ID().Root}
	tr := &lookupwire.FedTracker{}
	lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, tr, f.update)
	spy := &defSpy{Lookups: lk, ended: make(chan error, 4)}
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	ctl.SetOpened(openFunc(spy, h, win.top, life))

	// Make go.mod unsaved, then person quick-opens b.go.
	win.open("go.mod")
	win.edit("1.21", "1.22")
	win.quickOpen("b.go")
	select {
	case <-spy.ended:
	case <-time.After(1500 * time.Millisecond):
		// If it didn't ask at all, that's the fixed behavior — pass!
		return
	}
	// Now save go.mod so every buffer is clean.
	win.quickOpen("go.mod")
	if !win.l.W.Run(win.sf, ui.CmdSave) {
		t.Fatal("CmdSave failed")
	}
	win.until("go.mod saved", func() bool { return len(win.unsaved()) == 0 })

	// Hover via Late's hoverFunc (nil feed) must NOT be stuck silent "unsaved buffer".
	hv := hoverFunc(lk, ctl.Unsaved)
	at := ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello", Seen: filestore.Hash(sha256.Sum256([]byte(hoverSrc)))}
	text, why, err := hv(context.Background(), at)
	if err != nil || text == "" || why == "unsaved buffer" {
		t.Fatalf("after saving go.mod, hoverFunc stuck: text=%q why=%q err=%v (HoverReady=%q)", text, why, err, h.HoverReady())
	}
}

// Attack 2: after toggling Lookups mode (ModeOff/ModeIndex -> ModeGopls, or
// ModeGopls -> ModeIndex -> ModeGopls), Handle.SetMode sets status to
// StatusStopped ("stopped"), so a person's own open of a .go file never
// starts gopls.
func TestZZRev2OwnOpenAfterLookupsModeToggledStartsGopls(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start front.Mode
		mid   front.Mode // optional intermediate toggle if start == ModeGopls
	}{
		{"off_to_gopls", front.ModeOff, front.ModeOff},
		{"index_to_gopls", front.ModeIndex, front.ModeIndex},
		{"gopls_to_index_to_gopls", front.ModeGopls, front.ModeIndex},
		{"gopls_to_off_to_gopls", front.ModeGopls, front.ModeOff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := openRig(t, tc.start, front.Options{}, "")
			if tc.start == front.ModeGopls {
				r.h.SetMode(tc.mid)
			}
			r.h.SetMode(front.ModeGopls)
			if r.h.Mode() != front.ModeGopls {
				t.Fatalf("mode=%v, want ModeGopls", r.h.Mode())
			}
			r.open(r.abs("a.go"))
			select {
			case err := <-r.spy.ended:
				if err != nil {
					t.Fatalf("open warm err: %v", err)
				}
			case <-time.After(1 * time.Second):
				t.Fatalf("after toggling mode (%s), h.Status()=%q; own open of a.go never started gopls (asked=%d, starts=%d)",
					tc.name, r.h.Status(), r.spy.count(), r.count("start"))
			}
		})
	}
}

// Attack 4: two quick opens where the first is not on disk (e.g. new unwritten
// cmd-N tab or outside-root library file) and the second is a real .go file in
// the worktree: the first grabs openFunc's warming slot and spawns a goroutine
// before checking filepath.IsLocal/os.Stat, so the second open is dropped and
// gopls never starts.
func TestZZRev2OwnOpenTwoQuickOpensFirstNotOnDiskDropsSecond(t *testing.T) {
	for _, first := range []string{"missing.go", filepath.Join(t.TempDir(), "outside.go")} {
		name := "missing"
		if filepath.IsAbs(first) {
			name = "outside"
		}
		t.Run(name, func(t *testing.T) {
			dropped := 0
			const trials = 5
			for range trials {
				r := openRig(t, front.ModeGopls, front.Options{}, "")
				p1 := first
				if !filepath.IsAbs(p1) {
					p1 = r.abs(p1)
				}
				r.open(p1)
				r.open(r.abs("a.go"))
				select {
				case <-r.spy.ended:
				case <-time.After(1 * time.Second):
					dropped++
				}
			}
			if dropped > 0 {
				t.Fatalf("second open of a.go dropped in %d/%d trials when preceded by %s", dropped, trials, name)
			}
		})
	}
}
