package front

import (
	"context"
	"strings"
	"testing"
	"time"
)

// idleOrphans is the idle tick once Options.Idle has passed for every
// folder no editor uses (and for a repo all of whose folders are such, or
// that has none): what Release now leaves to the tick (gopls-keep).
func idleOrphans(fr *Front) {
	idle, _, _ := fr.limits()
	old := time.Now().Add(-idle - time.Second)
	type aged struct {
		r       *repo
		orphans []*folder
		all     bool
	}
	var rs []aged
	withLock(&fr.mu, func() { // Front.mu, then r.mu after: never r.mu inside it (forget takes r.mu first)
		for _, r := range fr.repos {
			a := aged{r: r, all: true}
			for _, f := range r.folders {
				if f.orphan {
					a.orphans = append(a.orphans, f)
				} else {
					a.all = false
				}
			}
			rs = append(rs, a)
		}
	})
	for _, a := range rs {
		withLock(&a.r.mu, func() {
			for _, f := range a.orphans {
				f.lastAsked = old
			}
			if a.all {
				a.r.lastUse = old
			}
		})
	}
	fr.tick()
}

// folderAdds counts didChangeWorkspaceFolders that added root.
func folderAdds(fk *fake, root string) int {
	n := 0
	for _, r := range fk.methods("workspace/didChangeWorkspaceFolders") {
		p := string(r.Params)
		if i := strings.Index(p, `"removed"`); i >= 0 {
			p = p[:i]
		}
		if strings.Contains(p, root) {
			n++
		}
	}
	return n
}

// gopls-keep (a): the last editor of a worktree closes or sleeps; its
// folder stays in gopls and gopls runs on. A new editor there within the
// idle time is answered by the same gopls with no folder added again; once
// the idle time passes, the tick drops the folder and stops gopls.
func TestKeepReleaseLeavesFolderAndGopls(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path)); err != nil {
		t.Fatal(err)
	}
	h.Release()
	time.Sleep(100 * time.Millisecond) // the old rule dropped in the background by now
	if removed(fk, root) || alive(fk) != 1 {
		t.Fatalf("after Release: folder removed %v, %d gopls; want kept", removed(fk, root), alive(fk))
	}
	g := fr.Handle(root, ModeGopls, nil)
	if _, err := g.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path)); err != nil {
		t.Fatal(err)
	}
	if n, a := len(fk.methods("start")), folderAdds(fk, root); n != 1 || a != 1 {
		t.Fatalf("coming back: %d starts, %d folder adds; want 1 and 1", n, a)
	}
	g.Release()
	idleOrphans(fr.Front)
	wait(t, fr.stop, "idle")
	eventually(t, "gopls exits", func() bool { return alive(fk) == 0 })
	eventually(t, "no records left", func() bool {
		fr.mu.Lock()
		defer fr.mu.Unlock()
		return len(fr.folders)+len(fr.repos) == 0
	})
}

// gopls-keep (a): leaving gopls mode still drops at once (only Release
// changed): an editor that turns gopls off wants it gone.
func TestKeepModeOffStillDrops(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	defer h.Release()
	if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path)); err != nil {
		t.Fatal(err)
	}
	h.SetMode(ModeIndex)
	eventually(t, "gopls exits", func() bool { return alive(fk) == 0 })
}

// gopls-keep (c): while a question waits, Doing says "starting" during
// the start, then (the folder added, gopls working) "type-checking"; the
// status is "loading" from the add until the first answer, then "ready".
func TestKeepDoingAndLoadingStatus(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	rec := &recorder{}
	h := fr.Handle(root, ModeGopls, rec.note)
	defer h.Release()
	if w, _ := h.Doing(); w != "starting" {
		t.Fatalf("before any question: %q, want starting", w)
	}
	fk.set("holdinit", "")
	fk.set("hold", "")
	done := make(chan error, 1)
	go func() {
		_, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
		done <- err
	}()
	waitFake(t, fk, "initialize", 1)
	if w, _ := h.Doing(); w != "starting" {
		t.Fatalf("during the start: %q, want starting", w)
	}
	fk.unset("holdinit")
	eventually(t, "type-checking, status loading", func() bool {
		w, _ := h.Doing()
		return w == "type-checking" && h.Status() == StatusLoading
	})
	fk.unset("hold")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	rec.waitLast(t, StatusReady)
}
