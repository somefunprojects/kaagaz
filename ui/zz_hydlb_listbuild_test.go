package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// BIG (promise 1 & 2, list and text while the review builds): during firstBuild,
// the pane shows git's list, yet reviewTextIn returns the full review text before gitSwap.
func TestZZHydlbTextBeforeSwapDuringFirstBuild(t *testing.T) {
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 16 * 64 // span multiple frames while building the first composite

	const n = 200
	files := map[string]string{}
	for i := 0; i < n; i++ {
		files[fmt.Sprintf("p%02d/f%04d.go", i/25, i)] = fmt.Sprintf("package p\n\nfunc F%d() int {\n\treturn %d\n}\n", i, i)
	}
	r := newGitRig(t, files, func(root string) {
		for i := 0; i < n; i++ {
			writeFile(t, root, fmt.Sprintf("p%02d/f%04d.go", i/25, i), fmt.Sprintf("package p\n\nfunc F%d() int {\n\treturn %d + 1\n}\n// changed\n", i, i))
		}
	})
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })

	r.release()
	s.until("document landed while composite still building", func() bool {
		return w.rv.shown != nil && w.firstBuild()
	})
	if !w.gitUp() {
		t.Fatal("premise: git's list already swapped before firstBuild ended")
	}
	s.frame()
	if !w.gitUp() || !w.firstBuild() {
		t.Fatalf("premise: expected gitUp and firstBuild to hold (gitUp=%v, firstBuild=%v)", w.gitUp(), w.firstBuild())
	}
	if all := strings.Join(s.c.texts, "\n"); !strings.Contains(all, gitBuilding) {
		t.Fatalf("premise: pane does not show building line:\n%s", all)
	}

	probe := w.ReviewText()
	ctl := r.ctlText()
	if !w.gitUp() {
		t.Fatal("premise: swap happened while reading ctlText (lower codeStep)")
	}
	for form, txt := range map[string]string{"probe": probe, "control": ctl} {
		if !strings.HasPrefix(txt, listOnly+": ") {
			t.Errorf("%s: returned non-list-only text before swap while pane still shows git's list:\n%.300s", form, txt)
		}
	}
}

// BIG (promise 2, text at the swap): when a press holds gitSwap for one frame,
// the pane still paints git's list, yet reviewTextIn returns the full review text.
func TestZZHydlbTextBeforeSwapDuringPressHold(t *testing.T) {
	r := newGitRig(t, nil, func(root string) {
		writeFile(t, root, Sample, SampleText+"// agent\n")
	})
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })

	r.release()
	for end := time.Now().Add(20 * time.Second); ; {
		w.mu.Lock()
		ready := w.rvRes != nil
		w.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(end) {
			t.Fatal("waited in vain for review loader result")
		}
		time.Sleep(time.Millisecond)
	}

	// Hold the swap for one frame via a press in the review pane, and ask
	// Control.Show(AsText: true) during that exact held frame.
	w.rv.git.pressed = true
	ctl := NewControl(w, wire.NewHub(nil))
	type ans struct {
		text string
		err  error
	}
	ch := make(chan ans, 1)
	go func() {
		v, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		ch <- ans{v.Text, err}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		n := len(w.jobs)
		w.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}

	s.frame() // poll takes rvRes, gitSwap defers one frame (waited=true), runJobs takes reviewTextIn, paintSide draws git's list

	if !w.gitUp() || !w.rv.git.waited || w.rv.shown == nil {
		t.Fatalf("premise: expected gitUp, waited, and shown on held frame (up=%v, waited=%v, shown=%v)", w.gitUp(), w.rv.git.waited, w.rv.shown != nil)
	}
	if all := strings.Join(s.c.texts, "\n"); !strings.Contains(all, gitBuilding) {
		t.Fatalf("premise: pane did not paint building line on held frame:\n%s", all)
	}

	var got ans
	select {
	case got = <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("Control.Show did not finish")
	}
	if got.err != nil {
		t.Fatal(got.err)
	}
	probe := w.ReviewText()
	for form, txt := range map[string]string{"probe": probe, "control": got.text} {
		if !strings.HasPrefix(txt, listOnly+": ") {
			t.Errorf("%s: returned non-list-only text on held frame while pane still shows git's list:\n%.300s", form, txt)
		}
	}
}

// SMALL (promise 2, marked list text): for a root-level rename (no directory cell),
// gitText checks c.Role != view.CellPath and drops the space after "→".
func TestZZHydlbRootRenameSpaceInText(t *testing.T) {
	r := newGitRig(t, map[string]string{"old.go": "package main\n\nfunc Old() {}\n"}, func(root string) {
		runGit(t, root, "mv", "old.go", "new.go")
	})
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	s.frame()

	for form, txt := range map[string]string{"probe": w.ReviewText(), "control": r.ctlText()} {
		if !strings.Contains(txt, "old.go → new.go") {
			t.Errorf("%s: root-level rename missing space after arrow:\n%s", form, txt)
		}
	}
}
