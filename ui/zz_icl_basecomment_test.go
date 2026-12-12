package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/wire"
)

// When a removed line belongs to a read-only fallback-copy item (e.g. a last
// line that lost its final newline) right below a live item, default context no
// longer bleeds across it, so BaseHome returns false. Jumping to an existing
// base comment on that still-removed line must not tell the reviewer it is
// "(no longer removed)".
func TestZZICLJumpToBaseOnFallbackCopyDoesNotClaimNoLongerRemoved(t *testing.T) {
	base := "l1\nl2\nl3\nl4\nold5\nl6\nold7\n"
	now := "l1\nl2\nl3\nl4\nnew5\nl6\nnew7" // line 7 lost its final newline -> fallbackCopy
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{"_other.txt": "k\n", "f.txt": base}); err != nil {
		t.Fatal(err)
	}
	r := &orderRig{root: root}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "_other.txt", Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	r.foldRig = foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}
	r.ctl = NewControl(l.W, wire.NewHub(nil))
	t.Cleanup(func() { r.l.Close() })
	r.s.settle()

	if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(now), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewPane)
	r.reload()

	offOld7 := strings.Index(base, "old7")
	cBase, err := r.w.cfg.Book.AddBase("f.txt", comments.BaseSelection{
		Base:  r.w.rv.shown.Scope,
		Label: r.w.rv.shown.BaseLabel(),
		Text:  base,
		Start: offOld7,
		End:   offOld7 + len("old7\n"),
		Quote: "old7\n",
	}, "about removed old7", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	r.w.bookChanged()
	r.frames()
	r.w.setFocus(r.s.h, paneRight)
	r.w.jumpToComment(r.s.h, cBase.ID)
	r.frames()
	if strings.Contains(r.w.Message(), "no longer removed") {
		t.Errorf("jumpToBase on still-removed fallback-copy line 7 falsely said %q", r.w.Message())
	}
}
