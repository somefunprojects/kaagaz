package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// callRig is a review of changed Go files on a headless surface, every row
// painted, the keys in the review.
type callRig struct {
	foldRig
	root string
}

func callFiles(v int, extra bool) map[string]string {
	f := map[string]string{
		"a/aaa.go":       fmt.Sprintf("package a\n\nfunc Zed() int { return %d }\n", v),
		"cmd/main.go":    fmt.Sprintf("package main\n\nimport \"x/srv\"\n\nfunc main() { srv.Handle(%d) }\n", v),
		"srv/handler.go": fmt.Sprintf("package srv\n\nfunc Handle(n int) { helper(n + %d) }\n", v),
		"srv/helper.go":  fmt.Sprintf("package srv\n\nfunc helper(n int) int { return n * %d }\n", v),
	}
	if extra {
		f["a/aaa.go"] += "\n// Zed2 is new.\nfunc Zed2() {}\n"
		f["srv/helper.go"] = "package srv\n\nfunc helper(n int) int { return extra(n) * 2 }\n\n// extra is new.\nfunc extra(n int) int { return n }\n"
	}
	return f
}

func newCallRig(t *testing.T) *callRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, callFiles(1, false)); err != nil {
		t.Fatal(err)
	}
	r := &callRig{root: root}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "cmd/main.go", Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	r.foldRig = foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}
	t.Cleanup(func() { r.l.Close() })
	inRank(r.w) // the view in the rank, the call order's walk apart from it
	r.s.settle()
	// the agent's edits, after the session's base was taken
	r.write(callFiles(2, false))
	r.w.Run(r.s.h, CmdReviewPane)
	r.w.Run(r.s.h, CmdReviewReload)
	r.waitItems(4)
	return r
}

func (r *callRig) write(files map[string]string) {
	for p, data := range files {
		if err := os.WriteFile(filepath.Join(r.root, filepath.FromSlash(p)), []byte(data), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
}

// waitItems waits for a review of n items and paints every row.
func (r *callRig) waitItems(n int) {
	r.t.Helper()
	r.s.until(fmt.Sprintf("a review of %d items", n), func() bool {
		return !r.w.Busy() && len(r.w.ReviewItems()) == n && r.w.rv.order != nil && len(r.w.rv.order.keys) == n
	})
	r.w.setFocus(r.s.h, paneRight)
	full := r.s.size
	r.s.size.Y = 9000
	r.frames()
	r.s.size = full
	r.frames()
}

// step presses a call-order key and returns the item the caret is in and
// the strip's note.
func (r *callRig) step(id string) (string, string) {
	r.t.Helper()
	r.w.Run(r.s.h, id)
	r.frames()
	it := r.w.caretItem()
	if it == nil {
		return "", r.w.Message()
	}
	return strings.Join(it.Decls, "+"), r.w.Message()
}

func (r *callRig) wantSteps(id string, want ...string) {
	r.t.Helper()
	for _, w := range want {
		decl, note := r.step(id)
		if got := decl + " | " + note; got != w {
			r.t.Fatalf("%s: got %q, want %q", id, got, w)
		}
	}
}

// Cases (1) and (5): main, the handler it calls, the helper that calls,
// then the unrelated function whose path sorts first; at the end the step
// stops where it is and says so, as the item step does; back from there.
func TestCallOrderStepsAndStopsAtTheEnd(t *testing.T) {
	r := newCallRig(t)
	r.wantSteps(CmdCallNext,
		"func main | call order 1/4",
		"func Handle | call order 2/4",
		"func helper | call order 3/4",
		"func Zed | call order 4/4",
		"func Zed | No more items in call order",
	)
	r.wantSteps(CmdCallPrevious,
		"func helper | call order 3/4",
		"func Handle | call order 2/4",
		"func main | call order 1/4",
		"func main | No more items in call order",
	)
	// the item step keeps the review's own order: from main, the head after
	// main's in the view, whatever the call order
	snap, heads := r.w.rv.code.src.Current(), r.w.codeHeads()
	var view []string
	for _, hd := range heads {
		view = append(view, strings.Join(snap.ItemOf(hd).Decls, "+"))
	}
	if strings.Join(view, ",") != "func Zed,func main,func Handle,func helper" {
		t.Fatalf("the view's order: %q", view)
	}
	if d, _ := r.step(CmdItemNext); d != "func Handle" {
		t.Fatalf("item step from main: %q", d)
	}
}

// Case (4): an agent edits files mid-review: the items seen keep their
// places, the new ones go at the end (in their own call order), and the
// count follows.
func TestCallOrderKeepsPlacesWhenFilesChange(t *testing.T) {
	r := newCallRig(t)
	r.wantSteps(CmdCallNext, "func main | call order 1/4", "func Handle | call order 2/4")
	r.write(callFiles(2, true))
	r.w.Run(r.s.h, CmdReviewReload)
	r.waitItems(6)
	if it := r.w.caretItem(); it == nil || strings.Join(it.Decls, "+") != "func Handle" {
		t.Fatalf("the reload moved the caret: %v", it)
	}
	// called fresh, extra would come right after helper, before Zed
	fresh := nextCallOrder(nil, r.w.rv.sess.Doc())
	if kept := r.w.rv.order; slices.Equal(fresh.keys, kept.keys) || len(fresh.keys) != len(kept.keys) {
		t.Fatalf("kept order %q, fresh %q", kept.keys, fresh.keys)
	}
	r.wantSteps(CmdCallNext,
		"func helper | call order 3/6",
		"func Zed | call order 4/6",
		"func extra | call order 5/6",
		"func Zed2 | call order 6/6",
	)
}

// A review of another base starts its order afresh.
func TestCallOrderAnotherBaseStartsAfresh(t *testing.T) {
	r := newCallRig(t)
	doc := r.w.rv.sess.Doc()
	prev := &callOrder{scope: doc.Scope, keys: []string{"x"}, rank: map[string]int{"x": 0}}
	same := nextCallOrder(prev, doc)
	other := nextCallOrder(&callOrder{scope: "another base", keys: slices.Clone(same.keys)[1:], rank: nil}, doc)
	if !slices.Equal(other.keys, nextCallOrder(nil, doc).keys) {
		t.Fatalf("another base kept the old order: %q", other.keys)
	}
	if slices.Contains(same.keys, "x") {
		t.Fatal("a key gone from the review stayed in the order")
	}
}
