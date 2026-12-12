package embed

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// Job D: the session keeps both sides' file tabs, which side has the keys,
// the orientation and the divider's share; results are never kept.

// onWS runs fn with the view's workspace on the UI goroutine.
func (r *rig) onWS(fn func(ws *ui.Workspace, h port.Host)) {
	r.sf.on(func(_ port.Client, h port.Host) {
		if ws := r.ed.cl.ws.Load(); ws != nil {
			fn(ws, h)
		}
	})
}

func TestStateDirTwoSidesBack(t *testing.T) {
	root, dir := stateRoot(t)
	writeFile(t, root, "gone.go", "package a\n")
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.open("c.go", Lines{From: 200, To: 200})
	r.open("gone.go", Lines{})
	r.settle()
	r.onWS(func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdTabToSecond) // gone.go to a second side
		ws.Run(h, ui.CmdTabToFirst)  // and back: last in the first
		ws.Run(h, ui.CmdTabToSecond) // the second side: the review, gone.go
	})
	r.settle()
	var sides []ui.SideState
	var l ui.SidesLayout
	r.onWS(func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdOtherSide) // the first side: c.go is shown there
		ws.Run(h, ui.CmdTabSplit)  // c.go in both sides, the keys in the second
		sides, l = ws.TabsState(), ws.LayoutState()
	})
	if len(sides) != 2 || !slices.Contains(tabPaths(sides[1]), "c.go") || !slices.Contains(tabPaths(sides[1]), "gone.go") {
		t.Fatalf("before: %+v", sides)
	}
	r.closeNow()
	data, _ := os.ReadFile(filepath.Join(dir, "session.json"))
	var f sessionFile
	if err := json.Unmarshal(data, &f); err != nil || f.Version != 1 || len(f.Sides) != 2 || string(f.Focus) != "1" || f.Bottom == nil || f.Share == nil {
		t.Fatalf("session.json %s", data)
	}
	os.Remove(filepath.Join(root, "gone.go")) // a file gone on side 2: one line
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.reopened()
	waitFor(t, "the second side", func() bool {
		ok := false
		r2.onWS(func(ws *ui.Workspace, _ port.Host) {
			s := ws.TabsState()
			ok = len(s) == 2 && slices.Equal(tabPaths(s[1]), []string{"c.go"})
		})
		return ok
	})
	r2.settle()
	r2.onWS(func(ws *ui.Workspace, _ port.Host) {
		s := ws.TabsState()
		if !slices.Equal(tabPaths(s[0]), []string{"a.go", "c.go"}) || s[1].Tabs[0].Line != sides[1].Tabs[slices.Index(tabPaths(sides[1]), "c.go")].Line || ws.LayoutState() != l || ws.KeysSide() != 1 {
			t.Errorf("after: %+v layout %+v keys %d; before layout %+v", s, ws.LayoutState(), ws.KeysSide(), l)
		}
	})
	if note := r2.state("the note", func(s State) bool { return s.Note != "" }).Note; !strings.Contains(note, "gone.go (gone)") {
		t.Fatalf("note %q", note)
	}
	r2.closeNow()

	// an older file (job A's: one side, no layout) loads as one side
	putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "a.go"}, {Path: "c.go"}}, Active: 1})
	r3 := newRig(t, Options{Root: root, StateDir: dir})
	r3.reopened()
	r3.onWS(func(ws *ui.Workspace, _ port.Host) {
		if s := ws.TabsState(); len(s) != 2 || len(s[1].Tabs) != 0 || ws.KeysSide() != 0 || ws.LayoutState().Bottom {
			t.Errorf("an older file: %+v keys %d", s, ws.KeysSide())
		}
	})
	r3.closeNow()

	// garbage in the new fields: each dropped alone, the tabs kept
	os.WriteFile(filepath.Join(dir, "session.json"), []byte(`{"version":1,"sides":[{"tabs":[{"path":"a.go"}],"active":0},{"tabs":[{"path":"../x"}]}],"bottom":"yes","share":[1],"reviewSide":{}}`), 0o600)
	r4 := newRig(t, Options{Root: root, StateDir: dir})
	if got := r4.reopened(); !slices.Equal(tabPaths(got), []string{"a.go"}) {
		t.Fatalf("garbage in the new fields: %v", tabPaths(got))
	}
	r4.closeNow()
}

// Ruling 1 (front): a review tab the person closed stays closed after a
// restart; an open one comes back in its side and its place; an older
// file ("review": true or none) opens with it.
func TestStateDirReviewKept(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.open("c.go", Lines{})
	r.settle()
	r.onWS(func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdReviewPane)
		ws.Run(h, ui.CmdTabToFirst) // a.go c.go Review
		ws.Run(h, ui.CmdTabPrevious)
		ws.Run(h, ui.CmdTabPrevious) // a.go
		ws.Run(h, ui.CmdTabToSecond)
		ws.Run(h, ui.CmdTabToFirst) // c.go Review a.go
	})
	var before ui.SidesLayout
	r.onWS(func(ws *ui.Workspace, _ port.Host) { before = ws.LayoutState() })
	if before.ReviewSide != 0 || before.ReviewIndex != 1 || before.ReviewClosed {
		t.Fatalf("before: %+v", before)
	}
	r.closeNow()
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.reopened()
	var after ui.SidesLayout
	r2.onWS(func(ws *ui.Workspace, _ port.Host) { after = ws.LayoutState() })
	if after.ReviewSide != 0 || after.ReviewIndex != 1 || after.ReviewClosed {
		t.Fatalf("after: %+v", after)
	}
	r2.onWS(func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdReviewPane)
		ws.Run(h, ui.CmdTabClose)
	})
	r2.closeNow()
	r3 := newRig(t, Options{Root: root, StateDir: dir})
	r3.reopened()
	r3.onWS(func(ws *ui.Workspace, _ port.Host) {
		if l := ws.LayoutState(); !l.ReviewClosed {
			t.Errorf("a closed review came back: %+v", l)
		}
	})
	r3.closeNow()
	putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "a.go"}}, Active: 0}) // job A's file: no "review" field
	r4 := newRig(t, Options{Root: root, StateDir: dir})
	r4.reopened()
	r4.onWS(func(ws *ui.Workspace, _ port.Host) {
		if l := ws.LayoutState(); l.ReviewClosed || l.ReviewSide != 1 {
			t.Errorf("an older file: %+v", l)
		}
	})
	r4.closeNow()
}
