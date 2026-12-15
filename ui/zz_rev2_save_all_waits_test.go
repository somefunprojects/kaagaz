package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// Review 2 of the kgz save-all/discard-all gate wait (R105). Reviewer's
// tests only: each pins one clause of the promise.

type rev2Ans struct {
	res []wire.FileResult
	err error
}

func rev2Files(ctl *Control, ctx context.Context, do string) chan rev2Ans {
	done := make(chan rev2Ans, 1)
	go func() {
		res, err := ctl.Files(ctx, wire.FilesRequest{Do: do})
		done <- rev2Ans{res, err}
	}()
	return done
}

func rev2Code(err error) wire.Code {
	var we *wire.Error
	if errors.As(err, &we) {
		return we.Code
	}
	return ""
}

// Past the 2 s bound with the rename still holding the gate: nothing is
// done (a.go neither written renamed nor discarded) and the answer is busy,
// naming the rename.
func TestZZRev2SaveAllPastBoundAnswersBusyNamingTheRename(t *testing.T) {
	for _, do := range []string{"save-all", "discard-all"} {
		t.Run(do, func(t *testing.T) {
			w, m, s, wrote := revStartHeldRename(t, "a.go", nil, false)
			ctl := NewControl(w, wire.NewHub(nil))
			start := time.Now()
			var got rev2Ans
			select {
			case got = <-rev2Files(ctl, context.Background(), do):
			case <-time.After(8 * time.Second):
				t.Fatalf("%s did not answer within 8 s while the rename held the gate (bound is 2 s)", do)
			}
			took := time.Since(start)
			if took < 1500*time.Millisecond {
				t.Errorf("%s answered after %v: before its 2 s bound", do, took)
			}
			if rev2Code(got.err) != wire.CodeBusy || !strings.Contains(got.err.Error(), "still renaming Foo to Bar") || !strings.Contains(got.err.Error(), "nothing done") {
				t.Errorf("%s past its bound: res=%+v err=%v (code %q), want busy, \"nothing done: still renaming Foo to Bar\"", do, got.res, got.err, rev2Code(got.err))
			}
			if strings.Contains(m.get(memRoot+"/a.go"), "Bar()") {
				t.Errorf("%s past its bound wrote a.go renamed while b.go was not: %q", do, m.get(memRoot+"/a.go"))
			}
			if !w.DocumentOf("a.go").Modified() {
				t.Errorf("%s past its bound dropped a.go's renamed text", do)
			}
			wrote()
			s.until("the rename to end", func() bool { return len(w.gate.Holding()) == 0 })
		})
	}
}

// A standalone Close whose rename does not stop at the cancel (its write
// ignores ctx): the wait ends at its bound with the workspace closed, and
// the answer is closed, nothing written.
func TestZZRev2CloseWhileRenameIgnoresCancelAnswersClosed(t *testing.T) {
	for _, do := range []string{"save-all", "discard-all"} {
		t.Run(do, func(t *testing.T) {
			w, m, _, wrote := revStartHeldRename(t, "a.go", nil, false)
			ctl := NewControl(w, wire.NewHub(nil))
			done := rev2Files(ctl, context.Background(), do)
			select {
			case got := <-done:
				t.Fatalf("premise: %s answered before Close: %+v %v", do, got.res, got.err)
			case <-time.After(100 * time.Millisecond):
			}
			got := make(chan rev2Ans, 1)
			go func() { // Close may wait for the rename's write: let it go once save-all answered
				select {
				case a := <-done:
					got <- a
				case <-time.After(8 * time.Second):
					got <- rev2Ans{err: errors.New("no answer in 8 s")}
				}
				wrote()
			}()
			w.Close()
			a := <-got
			if rev2Code(a.err) != wire.CodeClosed {
				t.Errorf("%s with Close during its wait: res=%+v err=%v, want closed", do, a.res, a.err)
			}
			if strings.Contains(m.get(memRoot+"/a.go"), "Bar()") {
				t.Errorf("%s wrote a.go renamed after Close", do)
			}
		})
	}
}

// After Close (nothing held, a.go modified): closed, nothing written.
// On editor without the piece save-all wrote a.go and answered "saved".
func TestZZRev2FilesAfterCloseAnswersClosedAndWritesNothing(t *testing.T) {
	for _, do := range []string{"save-all", "discard-all"} {
		t.Run(do, func(t *testing.T) {
			const a = "package p\n\nfunc Foo() int {\n\treturn 1\n}\n"
			w, m, s := newMemWorkspace(t, map[string]string{"a.go": a}, "a.go", nil)
			caretOn(t, w, s, "Foo() int")
			s.typ("X")
			if !w.DocumentOf("a.go").Modified() {
				t.Fatal("premise: a.go modified")
			}
			ctl := NewControl(w, wire.NewHub(nil))
			w.Close()
			var got rev2Ans
			select {
			case got = <-rev2Files(ctl, context.Background(), do):
			case <-time.After(5 * time.Second):
				t.Fatalf("%s after Close did not answer", do)
			}
			if rev2Code(got.err) != wire.CodeClosed || len(got.res) != 0 {
				t.Errorf("%s after Close: res=%+v err=%v, want closed and no result", do, got.res, got.err)
			}
			if m.get(memRoot+"/a.go") != a {
				t.Errorf("%s after Close wrote a.go: %q", do, m.get(memRoot+"/a.go"))
			}
		})
	}
}

// A close for good (a forced close) during the wait: closed at once, not
// at the bound, nothing written.
func TestZZRev2CloseForGoodDuringWaitAnswersClosedAtOnce(t *testing.T) {
	w, m, s, wrote := revStartHeldRename(t, "a.go", nil, false)
	ctl := NewControl(w, wire.NewHub(nil))
	done := rev2Files(ctl, context.Background(), "save-all")
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	w.gate.CloseForGood()
	var got rev2Ans
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("save-all hung after CloseForGood")
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("save-all answered %v after CloseForGood: it waited for its bound, not the gate's move", took)
	}
	if rev2Code(got.err) != wire.CodeClosed {
		t.Errorf("save-all after CloseForGood: res=%+v err=%v, want closed", got.res, got.err)
	}
	if strings.Contains(m.get(memRoot+"/a.go"), "Bar()") {
		t.Error("save-all wrote a.go after CloseForGood")
	}
	wrote()
	_ = s
}

// The caller's ctx ends during the wait (kgz gave up): nothing done, and
// the answer is not "saved".
func TestZZRev2CtxEndsDuringWaitDoesNothing(t *testing.T) {
	w, m, s, wrote := revStartHeldRename(t, "a.go", nil, false)
	ctl := NewControl(w, wire.NewHub(nil))
	ctx, cancel := context.WithCancel(context.Background())
	done := rev2Files(ctl, ctx, "save-all")
	time.Sleep(100 * time.Millisecond)
	cancel()
	var got rev2Ans
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("save-all hung after its ctx ended")
	}
	if got.err == nil || len(got.res) != 0 {
		t.Errorf("save-all after its ctx ended: res=%+v err=%v, want an error and nothing done", got.res, got.err)
	}
	if strings.Contains(m.get(memRoot+"/a.go"), "Bar()") {
		t.Error("save-all wrote a.go after its ctx ended")
	}
	wrote()
	s.until("the rename to end", func() bool { return len(w.gate.Holding()) == 0 })
}
