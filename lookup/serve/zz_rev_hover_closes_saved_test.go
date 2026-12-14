package serve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Finding 1 (BIG, this piece's — Attack 2):
// feed.run(true) looks up each unsaved buffer in f.sent using the *current*
// result of f.names.Name(f.sub + u.Path). When an unsaved symlink buffer's
// target changes or the symlink is removed while the buffer is still unsaved,
// f.names.Name resolves to a different path than the key f.sent holds, so
// run(true) closes the overlay of a buffer this editor still has unsaved (and
// raises f.gen, dropping an in-flight cmd-click even though nothing was saved).
func TestZZRevHoverClosesSavedSymlinkRetargetClosesUnsaved(t *testing.T) {
	for _, how := range []string{"retarget", "remove"} {
		t.Run(how, func(t *testing.T) {
			r := newCsRig(t, false)
			e := r.editor()
			e.warm()

			link := filepath.Join(r.root, "link.go")
			if err := os.Symlink(filepath.Join(r.root, "a.go"), link); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}

			// Edit unsaved buffer "link.go" and cmd-click: f.names.Name("link.go")
			// resolves to "a.go", opening an overlay at root/a.go in gopls.
			e.edit("link.go", csT1)
			e.click("a.go", 6)

			// Hold a cmd-click in flight while link.go is still unsaved.
			got := e.heldClick("a.go", 6)

			// On disk, retarget or remove link.go while the buffer stays unsaved.
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			if how == "retarget" {
				if err := os.Symlink(filepath.Join(r.root, "b.go"), link); err != nil {
					t.Fatal(err)
				}
			}

			mark, c0 := len(r.logLines()), r.counts()
			e.restStep()
			closed := r.closedSince(mark)
			d := r.counts().sub(c0)

			r.setHold(false)
			c := <-got

			if len(closed) != 0 || d[4] != 0 {
				t.Errorf("%s: restStep closed %v (didClose=%d) while buffer link.go is still unsaved; want 0 closes", how, closed, d[4])
			}
			if c.v.Changed || strings.Contains(c.v.Fallback, "ask again") {
				t.Errorf("%s: in-flight click dropped (%v) even though no buffer was saved", how, c)
			}
		})
	}
}

// Finding 1b (BIG, this piece's — Attack 2, case-folding volumes such as APFS):
// On a case-insensitive filesystem, a case-only rename of an unsaved file on
// disk (a.go -> A.go), or another program creating new.go while an unsaved new
// buffer New.go is open, changes f.names.Name's spelling. feed.run(true) then
// misses f.sent's key and sends textDocument/didClose for a buffer this editor
// still has unsaved.
func TestZZRevHoverClosesSavedCaseRenameClosesUnsaved(t *testing.T) {
	// Probe whether the temp dir's volume folds case.
	probe := t.TempDir()
	if err := os.WriteFile(filepath.Join(probe, "case.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fi1, err1 := os.Stat(filepath.Join(probe, "case.go"))
	fi2, err2 := os.Stat(filepath.Join(probe, "CASE.GO"))
	if err1 != nil || err2 != nil || !os.SameFile(fi1, fi2) {
		t.Skip("filesystem is case-sensitive")
	}

	t.Run("case-rename", func(t *testing.T) {
		r := newCsRig(t, false)
		e := r.editor()
		e.warm()

		e.edit("a.go", csT1)
		e.click("a.go", 6)

		if err := os.Rename(filepath.Join(r.root, "a.go"), filepath.Join(r.root, "A.go")); err != nil {
			t.Fatal(err)
		}

		mark, c0 := len(r.logLines()), r.counts()
		e.restStep()
		closed := r.closedSince(mark)
		d := r.counts().sub(c0)
		if len(closed) != 0 || d[4] != 0 {
			t.Errorf("case-rename: restStep closed %v (didClose=%d) while buffer a.go is still unsaved; want 0 closes", closed, d[4])
		}
	})

	t.Run("new-file-case", func(t *testing.T) {
		r := newCsRig(t, false)
		e := r.editor()
		e.warm()

		e.edit("New.go", "package p\n\nvar NewVar = Hello()\n")
		e.click("a.go", 6)

		// Another program creates lowercase new.go on disk while New.go is still unsaved.
		if err := os.WriteFile(filepath.Join(r.root, "new.go"), []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		mark, c0 := len(r.logLines()), r.counts()
		e.restStep()
		closed := r.closedSince(mark)
		d := r.counts().sub(c0)
		if len(closed) != 0 || d[4] != 0 {
			t.Errorf("new-file-case: restStep closed %v (didClose=%d) while buffer New.go is still unsaved; want 0 closes", closed, d[4])
		}
	})
}

// Finding 1c (BIG, this piece's run(true) + older hoverRest dirty() check):
// Through hoverRest end-to-end: an unsaved symlink buffer without a .go suffix
// (link -> a.go) is fed by feed.run(false) under root/a.go (because
// f.names.Name resolves it to "a.go"), but hoverRest's dirty() checks
// front.GoRelevant(u.Path) on the raw path "link" (false). When link is
// removed/retargeted while still unsaved, hoverRest passes dirty(), rest()
// closes root/a.go's overlay, and HoverAt answers hover from disk instead of
// refusing "unsaved buffer".
func TestZZRevHoverClosesSavedSymlinkNonGoExtAnswersDiskWhileUnsaved(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()

	link := filepath.Join(r.root, "link")
	if err := os.Symlink(filepath.Join(r.root, "a.go"), link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	e.edit("link", csT1)
	e.click("a.go", 6) // feeds root/a.go overlay via f.names.Name("link") == "a.go"

	// Remove link while buffer "link" stays unsaved.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}

	rest := e.rest("a.go", 6)
	if rest.d[4] != 0 {
		t.Errorf("rest closed %d overlay(s) while buffer link (targeting a.go) is still unsaved; want 0", rest.d[4])
	}
	if rest.text != "" || rest.why != "unsaved buffer" {
		t.Errorf("rest with unsaved Go symlink buffer returned %v; want silent unsaved buffer", rest)
	}
}
