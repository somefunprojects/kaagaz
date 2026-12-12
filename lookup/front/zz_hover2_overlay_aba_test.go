package front

// Review finding (hover plumbing r2, lookup/front, P2):
// Handle.Hover discards ans.Others returned by queryFor. If another editor
// opens and closes an unsaved overlay on a new Go file (not in snap.Files /
// f.sent) while Handle.Hover is in flight, queryNow detects the churn via
// f.moved(c0) and records abs in ans.Others, while the post-call fr.asIs sees
// len(f.ov) == 0 and diff(f.sent, cur) == 0. DefinitionAsIs hands ans.Others
// back (so index/lookup drops it as FedMoved), whereas Handle.Hover drops
// ans.Others and returns the transient unsaved overlay's hover text as current.

import (
	"context"
	"path/filepath"
	"testing"
)

func TestZZHover2TransientOverlayABALeaksUnsavedText(t *testing.T) {
	fk, root, fr, h1 := readyHover(t)
	h2 := fr.Handle(root, ModeGopls, nil)
	t.Cleanup(h2.Release)

	fk.set("hover.json", `{"contents":{"kind":"plaintext","value":"func Hello() int // from h2 unsaved overlay"}}`)
	fk.set("hold", "")

	type out struct {
		text string
		err  error
	}
	ch := make(chan out, 1)
	go func() {
		text, err := hoverAt(context.Background(), t, h1, root)
		ch <- out{text, err}
	}()
	waitFake(t, fk, "textDocument/hover", 1)

	// While h1's hover is in flight, h2 opens and closes an unsaved new Go file
	// not present in snap.Files / f.sent. f.churn advances (c0 -> c0+4), but
	// f.ov returns to empty and f.sent still equals snap.
	newFile := filepath.Join(root, "new_unsaved.go")
	if err := h2.Open(newFile, 1, "package a\n\n// unsaved in h2\nfunc Helper() {}\n"); err != nil {
		t.Fatal(err)
	}
	if err := h2.Close(newFile); err != nil {
		t.Fatal(err)
	}
	fk.unset("hold")

	res := <-ch
	if res.err == nil || res.text != "" {
		t.Fatalf("BIG (P2): h1.Hover discarded ans.Others after transient overlay ABA and returned %q (err=%v); want refused", res.text, res.err)
	}
}
