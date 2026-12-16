package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Guard: Follow (alt-enter on a PATH:LINE ref) is the person's own open
// (showLines, not showAt) and tells SetOpened.
func TestZZRevOpenStartsGuardFollowTellsOpened(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": "package a\n// see b.go:1\n",
		"b.go": "package a\nfunc B() {}\n",
	})
	ctl := NewControl(w, wire.NewHub(nil))
	var got []string
	ctl.SetOpened(func(p string) { got = append(got, p) })
	s.settle()
	text := "package a\n// see b.go:1\n"
	at := strings.Index(text, "b.go:1") + 2
	w.FileEditor().SelectRange(s.h, at, at)
	if !w.Run(s.h, CmdFollow) {
		t.Fatal("CmdFollow did not run")
	}
	s.settle()
	if w.cur.path != "b.go" {
		t.Fatalf("after CmdFollow: %s shown, want b.go", w.cur.path)
	}
	wantTold(t, w, &got, "CmdFollow to b.go", "b.go")
}

// Guard: clicking the tab of a host's late backgrounded open goes through
// showBg/showAt and tells SetOpened nothing; a subsequent own open still tells.
func TestZZRevOpenStartsGuardBgHostTabClickTellsNothing(t *testing.T) {
	w, s, _, got := openedRig(t)
	o, err := w.Want("b.go")
	if err != nil {
		t.Fatal(err)
	}
	defer o.End()
	s.offUI(func() error { return o.Load(context.Background()) })
	s.openedQuick("n.md") // the person uses the screen in a tab that is not Go: no Go buffer unsaved (R124 (b))
	s.typeText("x")
	if err := o.Show(s.h, nil); err != nil || !o.Background() {
		t.Fatalf("Show: %v bg=%v", err, o.Background())
	}
	s.settle()
	s.pressTab("b.go", false)
	if w.cur.path != "b.go" {
		t.Fatalf("after the press: %s shown, want b.go", w.cur.path)
	}
	wantTold(t, w, got, "the person's pointer press on host's backgrounded b.go", "b.go")
	s.pressTab("a.go", false)
	wantTold(t, w, got, "subsequent own pointer press a.go", "a.go")
}

// Guard: cmd-click landing in another .go file reaches showIn outside showAt
// and tells SetOpened.
func TestZZRevOpenStartsGuardDefLandingTellsOpened(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": "package a\n\nvar X = Helper()\n",
		"b.go": "package a\n\nfunc Helper() int { return 1 }\n",
	})
	ctl := NewControl(w, wire.NewHub(nil))
	var got []string
	ctl.SetOpened(func(p string) { got = append(got, p) })
	w.SetDef(func(ctx context.Context, r DefRequest) (wire.LookupResult, error) {
		return wire.LookupResult{
			Layer: wire.LayerGopls,
			Groups: []wire.HitGroup{{
				Group: "code",
				Count: 1,
				Hits:  []wire.LookupHit{{Path: "b.go", Line: 3, Col: 6, Text: "func Helper() int { return 1 }"}},
			}},
		}, nil
	})
	s.settle()
	text := "package a\n\nvar X = Helper()\n"
	at := strings.Index(text, "Helper") + 2
	w.FileEditor().SelectRange(s.h, at, at)
	if !w.Run(s.h, CmdDefinition) {
		t.Fatal("CmdDefinition did not run")
	}
	s.until("b.go shown", func() bool { s.frame(); return w.cur.path == "b.go" })
	s.settle()
	wantTold(t, w, &got, "cmd-click landing in b.go", "b.go")
}

// Guard: SetOpened(nil) racing with showIn is data-race-free, and showIn's
// SetOpened call touches no disk on the UI goroutine.
func TestZZRevOpenStartsGuardUnbindRaceAndNoDisk(t *testing.T) {
	w, s, ctl, _ := openedRig(t)
	s.open("b.go")
	var hits []string
	stop := diskguard.Observe(func(op, path string) {
		hits = append(hits, op+" "+path)
	})
	defer stop()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 50 {
			ctl.SetOpened(func(string) {})
			ctl.SetOpened(nil)
		}
	}()
	for i := range 50 {
		if i%2 == 0 {
			w.switchTab(s.h, w.tabs["a.go"])
		} else {
			w.switchTab(s.h, w.tabs["b.go"])
		}
	}
	wg.Wait()
	if len(hits) > 0 {
		t.Fatalf("disk touched during showIn/SetOpened: %v", hits)
	}
}

// Guard: waitLine clamps a Doing Since earlier than the click (as when an
// earlier open started gopls) to the click's own time.
func TestZZRevOpenStartsGuardWaitLineCountedFromClick(t *testing.T) {
	r := newRefsRig(t, landFiles())
	r.settle()
	ft := newFakeWaitTicker(r.w)
	woke := make(chan struct{}, 8)
	r.w.SetWake(func() {
		select {
		case woke <- struct{}{}:
		default:
		}
	})
	// Simulate gopls already loading packages for 12s from an earlier open.
	r.w.SetDoing(func() (string, time.Time) {
		return "loading packages", time.Now().Add(-12 * time.Second)
	})
	a := r.run(CmdReferences, "Helper")
	<-ft.started
	ft.ch <- time.Now()
	<-woke
	r.frame()
	msg := r.w.Message()
	a.answer <- wire.LookupResult{}
	r.settle()
	if !strings.Contains(msg, "loading packages") {
		t.Fatalf("waiting line %q did not show loading packages", msg)
	}
	if strings.Contains(msg, "12s") || strings.Contains(msg, "11s") || strings.Contains(msg, "13s") {
		t.Fatalf("waiting line %q counted from earlier open instead of click", msg)
	}
}

// Guard: a deleted file's tab still switches safely through showIn, and a
// symlinked .go file inside the workspace tells its canonical path under root.
func TestZZRevOpenStartsGuardDeletedTabAndSymlink(t *testing.T) {
	w, s, _, got := openedRig(t)
	s.open("b.go")
	if err := os.Remove(filepath.Join(w.cfg.Root, "b.go")); err != nil {
		t.Fatal(err)
	}
	s.pressTab("a.go", false)
	wantTold(t, w, got, "pointer press on a.go", "a.go")
	s.pressTab("b.go", false)
	wantTold(t, w, got, "pointer press on deleted tab b.go (serve's stat asks nothing)", "b.go")

	// Symlink inside root pointing to c.go
	link := filepath.Join(w.cfg.Root, "link.go")
	if err := os.Symlink(filepath.Join(w.cfg.Root, "c.go"), link); err != nil {
		t.Fatal(err)
	}
	w.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "c.go", "link.go"}, nil })
	s.quickOpen()
	s.typ("link.go")
	s.settle()
	s.press(port.KeyEnter, 0)
	s.until("c.go shown via symlink", func() bool { s.frame(); return w.cur.path == "c.go" })
	s.settle()
	wantTold(t, w, got, "quick open of a symlinked file tells the name opened", "link.go")

	// New unwritten .go tab (cmd-N): safe through showIn (openFunc ignores missing file).
	s.nf("brandnew.go")
	s.until("brandnew.go shown", func() bool { s.frame(); return w.cur.path == "brandnew.go" })
	s.settle()
	wantTold(t, w, got, "new unwritten .go tab (cmd-N: no open act)")
}
