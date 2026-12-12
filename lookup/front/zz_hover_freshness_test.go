package front

// Review findings (P2, freshness by content / R64):
//  1. Another editor of the same process has an unsaved overlay open on a.go:
//     Handle.Hover discards ans.Others and queryNow ignores others, returning
//     the other editor's unsaved text as current to a saved editor.
//  2. A disk file changes during the hover call without another question's
//     send (both b == nil and b != nil): sentOther sees f.sent == snap, and
//     recheckCtx runs in defer after queryNow returns, so the stale hover
//     text is returned as current.
//  3. A recheck queues a mark in f.marks while hover is in flight: sentOther
//     does not call f.applyMarks(), so it misses the mark and returns the
//     potentially stale hover text as current.

import (
	"context"
	"path/filepath"
	"testing"
)

func TestZZHoverOtherEditorOverlayShownAsCurrent(t *testing.T) {
	fk, root, fr, h1 := readyHover(t)
	h2 := fr.Handle(root, ModeGopls, nil)
	t.Cleanup(h2.Release)

	// Editor B (h2) opens an unsaved edit of a.go before Editor A (h1) hovers.
	if err := h2.Open(filepath.Join(root, "a.go"), 1, "package a\n\n// Unsaved by editor B.\nfunc Hello() int { return 2 }\n\nvar X = Hello()\n"); err != nil {
		t.Fatal(err)
	}
	fk.set("hover.json", `{"contents":{"kind":"plaintext","value":"func Hello() int\n\nUnsaved by editor B."}}`)

	// Editor A (h1) holds the saved disk text and has never opened any overlay.
	got, err := hoverAt(context.Background(), t, h1, root)
	if !notAsIs(err, "other") {
		t.Fatalf("BIG (P2): h1.Hover returned another editor's unsaved text %q (err=%v); want NotAsIs(\"other\")", got, err)
	}
}

func TestZZHoverDiskChangeDuringCallShownAsCurrent(t *testing.T) {
	t.Run("no_batch", func(t *testing.T) {
		fk, root, _, h := readyHover(t)
		fk.set("hover.json", `{"contents":{"kind":"plaintext","value":"func Hello() int // v1"}}`)
		fk.set("hold", "")

		type out struct {
			text string
			err  error
		}
		ch := make(chan out, 1)
		go func() {
			text, err := hoverAt(context.Background(), t, h, root)
			ch <- out{text, err}
		}()
		waitFake(t, fk, "textDocument/hover", 1)

		// Disk file changes during the call (no other question runs send).
		write(t, filepath.Join(root, "a.go"), "package a\n\n// v2 on disk\nfunc Hello() string { return \"\" }\n\nvar X = Hello()\n")
		fk.unset("hold")

		res := <-ch
		if !notAsIs(res.err, "other") {
			t.Fatalf("BIG (P2): hover returned stale v1 text %q (err=%v) after a.go changed on disk during the call; want NotAsIs(\"other\")", res.text, res.err)
		}
	})

	t.Run("batch_file_changed_during_call", func(t *testing.T) {
		fk, root, _, h := readyHover(t)
		write(t, filepath.Join(root, "b.go"), "package a\n\n// v1\nvar B = 1\n")
		fk.set("hover.json", `{"contents":{"kind":"plaintext","value":"var B int // v1"}}`)
		fk.set("hold", "")

		type out struct {
			text string
			err  error
		}
		ch := make(chan out, 1)
		go func() {
			text, err := hoverAt(context.Background(), t, h, root)
			ch <- out{text, err}
		}()
		waitFake(t, fk, "textDocument/hover", 1)

		// The very file this hover's batch just sent changes again on disk
		// before gopls answers: recheckCtx runs in defer AFTER queryNow returns.
		write(t, filepath.Join(root, "b.go"), "package a\n\n// v2\nvar B = \"changed\"\n")
		fk.unset("hold")

		res := <-ch
		if !notAsIs(res.err, "other") {
			t.Fatalf("BIG (P2): hover returned stale text %q (err=%v) after batch file b.go changed on disk during the call; want NotAsIs(\"other\")", res.text, res.err)
		}
	})
}

func TestZZHoverQueuedMarkMissedBySentOther(t *testing.T) {
	fk, root, fr, h := readyHover(t)
	var f *folder
	withLock(&fr.mu, func() { f = fr.folders[root] })
	cl := h.Gopls()
	snap := snapOf(t, filepath.Join(root, "a.go"))

	fk.set("hold", "")
	type out struct {
		text string
		err  error
	}
	ch := make(chan out, 1)
	go func() {
		text, err := h.Hover(context.Background(), atCall(root), snap)
		ch <- out{text, err}
	}()
	waitFake(t, fk, "textDocument/hover", 1)

	// A recheck queues a mark saying gopls may hold different bytes for a.go.
	f.queue([]mark{{cl: cl, path: "a.go", blob: snap.Files["a.go"]}})
	fk.unset("hold")

	res := <-ch
	if !notAsIs(res.err, "other") {
		t.Fatalf("BIG (P2): sentOther missed queued recheck mark and returned %q (err=%v); want NotAsIs(\"other\")", res.text, res.err)
	}
}
