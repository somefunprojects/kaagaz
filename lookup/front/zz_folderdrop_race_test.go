package front

// A question racing its folder's drop (idle, Release, forget) gets an
// answer or a plain error, never a panic and never "lookups stopped"; an
// idle drop never stops another editor's lookups. The seam (onRouted)
// holds the question between its folder lookup and acquire, the drop runs
// there to completion, then the question goes on. No sleeps decide an
// order: each wait below is for a state that the step before makes certain.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

// queryKinds is every question a handle asks gopls (there is no
// completion in the front).
var queryKinds = []struct {
	name string
	ask  func(h *Handle, t *testing.T, root string) error
}{
	{"definition", func(h *Handle, t *testing.T, root string) error {
		_, err := h.Definition(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
		return err
	}},
	{"references", func(h *Handle, t *testing.T, root string) error {
		_, err := h.References(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
		return err
	}},
	{"implementations", func(h *Handle, t *testing.T, root string) error {
		_, err := h.Implementations(context.Background(), atCall(root), snapOf(t, atCall(root).Path))
		return err
	}},
	{"rename", func(h *Handle, t *testing.T, root string) error {
		_, err := h.Rename(context.Background(), atCall(root), snapOf(t, atCall(root).Path), "Renamed")
		return err
	}},
}

// plain fails t on a panic's error (ErrDead) or a dead service; any other
// error is a plain refusal (retry, off, stopped).
func plain(t *testing.T, fr *hooked, what string, err error) {
	t.Helper()
	if errors.Is(err, ErrDead) || fr.dead.Load() != nil {
		t.Fatalf("%s: lookups stopped (%v; dead %v)", what, err, fr.dead.Load())
	}
}

// once runs fn at the next routed question only.
func onceRouted(fr *hooked, fn func(f *folder)) {
	var o sync.Once
	fr.onRouted = func(f *folder) { o.Do(func() { fn(f) }) }
}

// The helper the two H4 flakes came from: a removal of main must not read
// as one of wt when wt's base name ("003") sits in main's parent's digits.
// Before the fix removed matched filepath.Base(root) as a substring.
func TestZZFolderURIBaseNameInParent(t *testing.T) {
	fk := newFake(t)
	parent := filepath.Join(realTemp(t), "TestH4IdleFolderDrop1003")
	main, wt := filepath.Join(parent, "002"), filepath.Join(parent, "003")
	uri, _ := goplsclient.PathToURI(main)
	params, _ := json.Marshal(map[string]any{"event": map[string]any{
		"added": []any{}, "removed": []any{map[string]string{"uri": uri, "name": "002"}}}})
	line, _ := json.Marshal(rec{PID: 1, Method: "workspace/didChangeWorkspaceFolders", Params: params})
	if err := os.WriteFile(filepath.Join(fk.dir, "log"), append(line, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if !removed(fk, main) {
		t.Fatal("main's removal not seen")
	}
	if removed(fk, wt) {
		t.Fatal("main's removal read as wt's: the base name 003 is in main's parent TestH4IdleFolderDrop1003")
	}
}

// Each kind: the folder is idle-dropped (and its gopls, holding no other
// folder, stopped) between the question's folder lookup and its acquire.
func TestZZQueryRacesIdleDrop(t *testing.T) {
	for _, k := range queryKinds {
		t.Run(k.name, func(t *testing.T) {
			fk := newFake(t)
			fr := newHooked(t, fk.options())
			root := newRepo(t)
			h := fr.Handle(root, ModeGopls, nil)
			defer h.Release()
			if err := k.ask(h, t, root); err != nil {
				t.Fatal(err) // gopls up, folder loaded
			}
			onceRouted(fr, func(f *folder) {
				fr.dropFolder(f, StatusIdle, false, nil)
				eventually(t, "the folder dropped at the seam", func() bool { return removed(fk, root) })
			})
			plain(t, fr, "the question at the drop", k.ask(h, t, root))
			fr.onRouted = nil
			eventually(t, "the editor's next question answers", func() bool { return k.ask(h, t, root) == nil })
			plain(t, fr, "after", nil)
		})
	}
}

// Each kind, two editors on one repo: B asks in wt; at the seam A (main)
// releases and its folder is dropped and forgotten, and wt is idle-dropped
// too. B's question answers or is refused plainly; then both B and a new
// editor on main get answers (nobody's lookups stopped).
func TestZZQueryRacesOtherEditorsDrop(t *testing.T) {
	for _, k := range queryKinds {
		t.Run(k.name, func(t *testing.T) {
			fk := newFake(t)
			o := fk.options()
			o.LockDir = realTemp(t)
			fr := newHooked(t, o)
			main := newRepo(t)
			wt := linkedWorktree(t, main)
			a, b := fr.Handle(main, ModeGopls, nil), fr.Handle(wt, ModeGopls, nil)
			defer b.Release()
			for _, c := range []struct {
				h    *Handle
				root string
			}{{a, main}, {b, wt}} {
				if err := k.ask(c.h, t, c.root); err != nil {
					t.Fatal(err)
				}
			}
			onceRouted(fr, func(f *folder) {
				a.Release()
				idleOrphans(fr.Front) // gopls-keep: Release leaves the drop to the idle tick
				eventually(t, "main's folder forgotten", func() bool {
					var gone bool
					withLock(&fr.mu, func() { gone = fr.folders[main] == nil })
					return gone
				})
				fr.dropFolder(f, StatusIdle, false, nil)
			})
			plain(t, fr, "B's question at the drops", k.ask(b, t, wt))
			fr.onRouted = nil
			eventually(t, "B answers", func() bool { return k.ask(b, t, wt) == nil })
			c := fr.Handle(main, ModeGopls, nil)
			defer c.Release()
			eventually(t, "a new editor on main answers", func() bool { return k.ask(c, t, main) == nil })
			plain(t, fr, "after", nil)
		})
	}
}

// Each kind: the asking editor itself is released at the seam and its
// folder record forgotten before the question acquires: a plain refusal.
func TestZZQueryAfterOwnReleaseAndForget(t *testing.T) {
	for _, k := range queryKinds {
		t.Run(k.name, func(t *testing.T) {
			fk := newFake(t)
			fr := newHooked(t, fk.options())
			root := newRepo(t)
			h := fr.Handle(root, ModeGopls, nil)
			if err := k.ask(h, t, root); err != nil {
				t.Fatal(err)
			}
			onceRouted(fr, func(f *folder) {
				h.Release()
				idleOrphans(fr.Front) // gopls-keep: Release leaves the drop to the idle tick
				eventually(t, "the folder forgotten", func() bool {
					var gone bool
					withLock(&fr.mu, func() { gone = fr.folders[root] == nil })
					return gone
				})
			})
			err := k.ask(h, t, root)
			plain(t, fr, "the released editor's question", err)
			if err == nil {
				t.Fatal("a released editor's question was answered")
			}
			fr.onRouted = nil
			if err := k.ask(h, t, root); err == nil {
				t.Fatalf("a question after Release = %v, want a refusal", err)
			}
			g := fr.Handle(root, ModeGopls, nil)
			defer g.Release()
			eventually(t, "a new editor answers", func() bool { return k.ask(g, t, root) == nil })
			plain(t, fr, "after", nil)
		})
	}
}

// Each kind: the only editor releases while gopls starts for its question
// (initialize held); the start's outcome is dropped, the question refused
// plainly, and a new editor starts gopls again.
func TestZZQueryReleaseDuringStart(t *testing.T) {
	for _, k := range queryKinds {
		t.Run(k.name, func(t *testing.T) {
			fk := newFake(t)
			fr := newHooked(t, fk.options())
			root := newRepo(t)
			h := fr.Handle(root, ModeGopls, nil)
			fk.set("holdinit", "")
			done := make(chan error, 1)
			go func() { done <- k.ask(h, t, root) }()
			waitFake(t, fk, "initialize", 1)
			h.Release()
			fk.unset("holdinit")
			plain(t, fr, "the question whose start was left", <-done)
			eventually(t, "the left gopls exits", func() bool { return alive(fk) == 0 })
			g := fr.Handle(root, ModeGopls, nil)
			defer g.Release()
			eventually(t, "a new editor answers", func() bool { return k.ask(g, t, root) == nil })
			if n := len(fk.methods("start")); n != 2 {
				t.Fatalf("%d gopls starts, want 2", n)
			}
			plain(t, fr, "after", nil)
		})
	}
}
