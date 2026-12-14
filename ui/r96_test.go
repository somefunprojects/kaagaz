package ui

// R96, simpler opens (workspace.go, "the order of opens"): one read per
// path; every asked file becomes a tab in asked order; a file is shown when
// it lands unless something newer is already on screen; a late file never
// takes the screen or the keys from what he is using. The attacks the
// builder's brief lists, through each entry point: the host's Open
// (Workspace.Open, embed's hooks), the control socket (Control.Show, `dt
// open`), Opening (embed's Editor.Open), and the person's keys.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func r96Files() map[string]string {
	return map[string]string{"a.go": "package a\n", "x.go": "x1\nx2\nx3\nx4\n", "y.go": "y\n", "z.go": "z\n", "ü dir/ñ.go": "ñ\n"}
}

// showAsync is a control Show (dt open) on its own goroutine.
func showAsync(ctl *Control, path string, lines *wire.LineRange) (chan wire.ViewInfo, chan error) {
	infos, errs := make(chan wire.ViewInfo, 1), make(chan error, 1)
	go func() {
		info, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: path, Lines: lines}})
		infos <- info
		errs <- err
	}()
	return infos, errs
}

// Host opens x, y, z with x's read hung: y and z are shown as they land, z
// last; nothing waits on x. When x lands it is a tab at its asked place
// (x y z), z stays shown.
func TestR96HungFirstHoldsNothing(t *testing.T) {
	for _, entry := range []string{"host", "control"} {
		t.Run(entry, func(t *testing.T) {
			w, g, s := gatedWorkspace(t, r96Files())
			ctl := NewControl(w, wire.NewHub(nil))
			gx := g.gate(w.cfg.Root + "/x.go")
			var errs []chan error
			for _, n := range []string{"x.go", "y.go", "z.go"} {
				if entry == "host" {
					if err := w.Open(s.h, n, nil); err != nil {
						t.Fatal(err)
					}
					continue
				}
				_, e := showAsync(ctl, n, nil)
				errs = append(errs, e)
				g.waitEntered(t, w.cfg.Root+"/"+n) // asked in this order
			}
			s.until("z.go shown with x.go still reading", func() bool { s.frame(); return w.Summary().File == "z.go" })
			if got := stripNames(w); got != "a.go y.go z.go" {
				t.Fatalf("strip %q while x.go reads", got)
			}
			if entry == "control" {
				for _, e := range errs[1:] {
					if err := s.pumpUntil(e); err != nil {
						t.Fatal(err)
					}
				}
			}
			close(gx)
			s.until("x.go a tab", func() bool { s.frame(); return w.fileTab(w.tabs["x.go"]) != nil })
			s.settle()
			if got, f := stripNames(w), w.Summary().File; got != "a.go x.go y.go z.go" || f != "z.go" {
				t.Fatalf("strip %q shown %s; want the asked order, z.go kept", got, f)
			}
			if m := w.Message(); !strings.Contains(m, "x.go ready") {
				t.Fatalf("strip %q: want x.go ready", m)
			}
			if entry == "control" {
				if err := s.pumpUntil(errs[0]); err != nil {
					t.Fatalf("x.go's Show: %v, want ok in the background", err)
				}
			}
		})
	}
}

// x then y: an older read landing while the newer reads is shown at once;
// the newer is shown over it when it lands. And the reverse: y lands
// first and stays shown; x is a tab only, the strip x y.
func TestR96OlderLandsWhileNewerReads(t *testing.T) {
	t.Run("older first", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, r96Files())
		gx, gy := g.gate(w.cfg.Root+"/x.go"), g.gate(w.cfg.Root+"/y.go")
		showAsyncHost(t, w, s, "x.go", "y.go")
		close(gx)
		s.until("x.go shown at once", func() bool { s.frame(); return w.Summary().File == "x.go" })
		close(gy)
		s.until("y.go shown over it", func() bool { s.frame(); return w.Summary().File == "y.go" })
		if got := stripNames(w); got != "a.go x.go y.go" {
			t.Fatalf("strip %q", got)
		}
	})
	t.Run("newer first", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, r96Files())
		gx, gy := g.gate(w.cfg.Root+"/x.go"), g.gate(w.cfg.Root+"/y.go")
		showAsyncHost(t, w, s, "x.go", "y.go")
		close(gy)
		s.until("y.go shown", func() bool { s.frame(); return w.Summary().File == "y.go" })
		close(gx)
		s.until("x.go read", func() bool { s.frame(); return !w.Loading() })
		s.settle()
		if got, f := stripNames(w), w.Summary().File; got != "a.go x.go y.go" || f != "y.go" {
			t.Fatalf("strip %q shown %s: the screen went back to an older request, or the order swapped", got, f)
		}
	})
}

func showAsyncHost(t *testing.T, w *Workspace, s *surface, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := w.Open(s.h, n, nil); err != nil {
			t.Fatal(err)
		}
	}
}

// x then y (dt): x lands, the person types in x, then y lands: x keeps the
// screen and the keys, every typed character is in x, y is a tab with the
// ready line, and the Show answers Background.
func TestR96TypedThenLateLandsInBackground(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	ctl := NewControl(w, wire.NewHub(nil))
	gx, gy := g.gate(w.cfg.Root+"/x.go"), g.gate(w.cfg.Root+"/y.go")
	if err := w.Open(s.h, "x.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/x.go")
	infos, errs := showAsync(ctl, "y.go", &wire.LineRange{From: 1, To: 1})
	g.waitEntered(t, w.cfg.Root+"/y.go")
	close(gx)
	s.until("x.go shown", func() bool { s.frame(); return w.Summary().File == "x.go" })
	for _, r := range "typed" {
		s.typeText(string(r))
		if r == 'p' {
			close(gy) // y.go lands mid-word
			s.until("y.go read", func() bool { s.frame(); return !w.Loading() })
		}
	}
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	if info := <-infos; !info.Background {
		t.Fatalf("Show answered %+v, want Background", info)
	}
	s.settle()
	if f := w.Summary().File; f != "x.go" {
		t.Fatalf("the late file took the screen: %s", f)
	}
	if got := w.tabs["x.go"].doc.Buf.Snapshot().Text().String(); !strings.HasPrefix(got, "typed") {
		t.Fatalf("x.go %q: the typing was split", got)
	}
	if got := w.tabs["y.go"].doc.Buf.Snapshot().Text().String(); got != "y\n" {
		t.Fatalf("y.go %q: typing reached the late file", got)
	}
	if m := w.Message(); !strings.Contains(m, "y.go ready") {
		t.Fatalf("strip %q", m)
	}
	if got := stripNames(w); got != "a.go x.go y.go" {
		t.Fatalf("strip %q", got)
	}
}

// The same path twice, host then dt, with different lines: one read, one
// tab, the second request's lines.
func TestR96SamePathTwiceOneRead(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	ctl := NewControl(w, wire.NewHub(nil))
	gx := g.gate(w.cfg.Root + "/x.go")
	if err := w.Open(s.h, "x.go", &wire.LineRange{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/x.go")
	_, errs := showAsync(ctl, "x.go", &wire.LineRange{From: 3, To: 3})
	s.until("the second request asked", func() bool {
		s.frame()
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.pending) == 2
	})
	close(gx)
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if r, _ := g.count(w.cfg.Root + "/x.go"); r != 1 {
		t.Fatalf("x.go read %d times", r)
	}
	if got := stripNames(w); got != "a.go x.go" {
		t.Fatalf("strip %q", got)
	}
	a, _ := w.FileEditor().Selection()
	if line := w.tabs["x.go"].doc.Buf.Snapshot().Text().OffsetToPoint(a).Line + 1; w.Summary().File != "x.go" || line != 3 {
		t.Fatalf("shown %s at line %d, want x.go at the newest request's line 3", w.Summary().File, line)
	}
}

// The person clicks another tab while host reads are in flight: no later
// landing of an earlier request takes the screen from the clicked tab.
func TestR96ClickedTabKeepsScreen(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	s.open("z.go")
	gx, gy := g.gate(w.cfg.Root+"/x.go"), g.gate(w.cfg.Root+"/y.go")
	showAsyncHost(t, w, s, "x.go", "y.go")
	s.readsEntered(g, w.cfg.Root, []string{"x.go", "y.go"})
	if !w.switchTab(s.h, w.tabs["a.go"]) {
		t.Fatal("no tab switch")
	}
	close(gy)
	close(gx)
	s.until("the reads", func() bool { s.frame(); return !w.Loading() })
	s.settle()
	if f := w.Summary().File; f != "a.go" {
		t.Fatalf("a landing took the clicked tab's screen: %s", f)
	}
	if got := stripNames(w); got != "a.go z.go x.go y.go" {
		t.Fatalf("strip %q", got)
	}
}

// A read that fails says so in one line and holds nothing back; reopening
// retries (R59a).
func TestR96FailedReadSaysSoAndHoldsNothing(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	ctl := NewControl(w, wire.NewHub(nil))
	g.fail[w.cfg.Root+"/x.go"] = errors.New("permission denied")
	gx := g.gate(w.cfg.Root + "/x.go")
	_, ex := showAsync(ctl, "x.go", nil)
	g.waitEntered(t, w.cfg.Root+"/x.go")
	if err := w.Open(s.h, "y.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("y.go shown while x.go reads", func() bool { s.frame(); return w.Summary().File == "y.go" })
	close(gx)
	if err := s.pumpUntil(ex); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("x.go's Show: %v, want the read's failure", err)
	}
	s.settle()
	if m := w.Message(); !strings.Contains(m, "x.go") || !strings.Contains(m, "permission denied") {
		t.Fatalf("strip %q: the failure is not said", m)
	}
	if st, _ := w.FileState("x.go"); st == "tab" || w.Summary().File != "y.go" {
		t.Fatalf("x.go %q, shown %s", st, w.Summary().File)
	}
	delete(g.fail, w.cfg.Root+"/x.go")
	if err := w.Open(s.h, "x.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("x.go reopened", func() bool { s.frame(); return w.Summary().File == "x.go" })
}

// Keys typed during the person's own pending open are dropped with the line
// and never reach the file that appears; the file is still shown (dropped
// keys are no use of the screen). A host open drops nothing.
func TestR96KeysDuringOwnOpenDroppedFileStillShown(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	gx := g.gate(w.cfg.Root + "/x.go")
	w.openFile(s.h, "x.go", "x.go", false) // quick open's enter
	g.waitEntered(t, w.cfg.Root+"/x.go")
	s.typeText("q")
	s.key("right")
	w.Event(s.h, port.PasteEvent{Text: "pasted"})
	if m := w.Message(); !strings.Contains(m, "still opening") {
		t.Fatalf("strip %q: the drop is not said", m)
	}
	close(gx)
	s.until("x.go shown", func() bool { s.frame(); return w.Summary().File == "x.go" })
	if a, x := w.tabs["a.go"].doc.Buf.Snapshot().Text().String(), w.tabs["x.go"].doc.Buf.Snapshot().Text().String(); a != "package a\n" || x != "x1\nx2\nx3\nx4\n" {
		t.Fatalf("a.go %q x.go %q: a dropped key landed", a, x)
	}
	// a host open drops nothing
	gy := g.gate(w.cfg.Root + "/y.go")
	if err := w.Open(s.h, "y.go", nil); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/y.go")
	s.typeText("k")
	if got := w.tabs["x.go"].doc.Buf.Snapshot().Text().String(); !strings.Contains(got, "k") {
		t.Fatalf("a host open dropped a key: x.go %q", got)
	}
	close(gy)
	s.until("y.go read", func() bool { s.frame(); return !w.Loading() })
	s.settle()
	if f := w.Summary().File; f != "x.go" {
		t.Fatalf("y.go took the screen after the person typed: %s", f)
	}
}

// Close while three reads are in flight: every Opening's Load returns
// (closed), and no read or wait outlives the window.
func TestR96CloseWithReadsInFlight(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	g.deaf = true // a hung disk: the reads end only when released
	gates := []chan struct{}{g.gate(w.cfg.Root + "/x.go"), g.gate(w.cfg.Root + "/y.go"), g.gate(w.cfg.Root + "/z.go")}
	var dones []chan error
	for _, n := range []string{"x.go", "y.go", "z.go"} {
		o, err := w.Want(n)
		if err != nil {
			t.Fatal(err)
		}
		d := make(chan error, 1)
		go func() { d <- o.Load(context.Background()) }()
		dones = append(dones, d)
	}
	s.readsEntered(g, w.cfg.Root, []string{"x.go", "y.go", "z.go"})
	w.Close()
	for i, d := range dones {
		select {
		case err := <-d:
			if err == nil {
				t.Fatalf("Load %d returned nil after Close", i)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("Load %d still waits after Close", i)
		}
	}
	for _, c := range gates {
		close(c)
	}
	ended := make(chan struct{})
	go func() { w.loaders.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("a read goroutine outlived Close")
	}
}

// A non-ASCII path through dt, with a newer person's open landing first:
// the same rules.
func TestR96NonASCIIPath(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	ctl := NewControl(w, wire.NewHub(nil))
	gn := g.gate(w.cfg.Root + "/ü dir/ñ.go")
	infos, errs := showAsync(ctl, "ü dir/ñ.go", nil)
	g.waitEntered(t, w.cfg.Root+"/ü dir/ñ.go")
	showNow(s, "y.go")
	close(gn)
	if err := s.pumpUntil(errs); err != nil {
		t.Fatal(err)
	}
	if info := <-infos; !info.Background {
		t.Fatalf("%+v: an older request landed over a newer one", info)
	}
	s.settle()
	if got, f := stripNames(w), w.Summary().File; got != "a.go ü dir/ñ.go y.go" || f != "y.go" {
		t.Fatalf("strip %q shown %s", got, f)
	}
}

// Repeat press: the same person's open asked twice while reading is one
// read and one tab, shown once.
func TestR96RepeatPress(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	gx := g.gate(w.cfg.Root + "/x.go")
	w.openFile(s.h, "x.go", "x.go", false)
	w.openFile(s.h, "x.go", "x.go", false)
	g.waitEntered(t, w.cfg.Root+"/x.go")
	close(gx)
	s.until("x.go shown", func() bool { s.frame(); return w.Summary().File == "x.go" })
	s.settle()
	if r, _ := g.count(w.cfg.Root + "/x.go"); r != 1 || stripNames(w) != "a.go x.go" {
		t.Fatalf("reads %d, strip %q", r, stripNames(w))
	}
	if m := w.Message(); strings.Contains(m, "ready") {
		t.Fatalf("strip %q: the first press's landing said ready over the second's", m)
	}
}

// Attack (fix1): Same-file delayed open when comment box, Quick Open, or Find
// is open vs closed.
func TestR96AttackSameFileDelayedWithBoxes(t *testing.T) {
	files := map[string]string{
		"a.go": "line1\nline2\nline3\nline4\nline5\n",
	}
	t.Run("comment box typed in does not yank", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, files)
		s.frame()
		o, err := w.Want("a.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o.End()
		w.run(s.h, CmdComment)
		s.frame()
		if w.comp == nil {
			t.Fatal("precondition: comment box should be open")
		}
		s.typeText("note")
		beforeA, beforeB := w.FileEditor().Selection()
		if err := o.Show(s.h, &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		if !o.Background() {
			t.Fatal("expected Background=true when person typed in comment box")
		}
		if w.comp == nil {
			t.Fatal("late same-file open closed comment box while person was typing")
		}
		afterA, afterB := w.FileEditor().Selection()
		if afterA != beforeA || afterB != beforeB {
			t.Fatalf("yanked selection (%d,%d)->(%d,%d)", beforeA, beforeB, afterA, afterB)
		}
	})
	t.Run("find box open protects screen; closed typing marks screen used", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, files)
		s.frame()
		o1, err := w.Want("a.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o1.End()
		w.run(s.h, CmdFind)
		s.frame()
		s.typeText("line4")
		if err := o1.Show(s.h, &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		if !o1.Background() {
			t.Fatal("active find box should protect screen from late open")
		}
		// Close find box, then type in a.go while a new same-file open is pending.
		w.Event(s.h, port.Stroke{Key: port.KeyEscape})
		s.frame()
		o2, err := w.Want("a.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o2.End()
		s.typeText("x")
		beforeA, beforeB := w.FileEditor().Selection()
		if err := o2.Show(s.h, &wire.LineRange{From: 1, To: 1}); err != nil {
			t.Fatal(err)
		}
		if !o2.Background() {
			t.Fatal("expected Background=true after typing in closed-box file")
		}
		afterA, afterB := w.FileEditor().Selection()
		if afterA != beforeA || afterB != beforeB {
			t.Fatalf("yanked selection (%d,%d)->(%d,%d)", beforeA, beforeB, afterA, afterB)
		}
	})
	t.Run("quick open box open protects screen from late open", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, files)
		s.frame()
		o, err := w.Want("a.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o.End()
		w.run(s.h, CmdQuickOpen)
		s.frame()
		s.typeText("a")
		if err := o.Show(s.h, &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		if !o.Background() {
			t.Fatal("active quick open box should protect screen from late open")
		}
	})
}

// Attack (fix1): Three overlapping opens of the same path (control, host,
// person/Opening) landing in different orders, both foreground and background.
func TestR96AttackThreeOverlappingSamePath(t *testing.T) {
	t.Run("foreground newest wins and older control is background", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, r96Files())
		hub := wire.NewHub(nil)
		ctl := NewControl(w, hub)
		gx := g.gate(w.cfg.Root + "/x.go")

		// 1 (oldest): control Show line 1
		infos, errs := showAsync(ctl, "x.go", &wire.LineRange{From: 1, To: 1})
		g.waitEntered(t, w.cfg.Root+"/x.go")
		// 2 (middle): host Opening line 2
		o2, err := w.Want("x.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o2.End()
		load2 := make(chan error, 1)
		go func() { load2 <- o2.Load(context.Background()) }()
		// 3 (newest): UI Open line 4
		if err := w.Open(s.h, "x.go", &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		close(gx)
		if err := s.pumpUntil(errs); err != nil {
			t.Fatal(err)
		}
		if err := s.pumpUntil(load2); err != nil {
			t.Fatal(err)
		}
		if err := o2.Show(s.h, &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Fatal(err)
		}
		info := <-infos
		s.settle()
		if info.Background || info.Lines != nil {
			t.Fatalf("oldest control Show for already-in-front x.go returned Background=%v Lines=%v, want Background=false and Lines=nil (must not claim its line or background)", info.Background, info.Lines)
		}
		const wantNote = "not moved to line 1: screen in use"
		if info.Note != wantNote {
			t.Fatalf("oldest control Show for already-in-front x.go returned Note=%q, want %q", info.Note, wantNote)
		}
		if w.inBg != nil {
			t.Fatalf("oldest control Show for already-in-front x.go left w.inBg=%+v, want nil", w.inBg)
		}
		if _, ok := w.bgByPath["x.go"]; ok {
			t.Fatalf("oldest control Show for already-in-front x.go left bgByPath entry for x.go (bgByPath=%v)", w.bgByPath)
		}
		if !o2.Background() {
			t.Fatal("middle Opening reported Background=false")
		}
		a, _ := w.FileEditor().Selection()
		if line := w.tabs["x.go"].doc.Buf.Snapshot().Text().OffsetToPoint(a).Line + 1; line != 4 {
			t.Fatalf("line=%d, want newest 4", line)
		}
	})
	t.Run("background keeps newest lines regardless of landing order", func(t *testing.T) {
		w, g, s := gatedWorkspace(t, r96Files())
		gx := g.gate(w.cfg.Root + "/x.go")

		// 1 (oldest): line 1
		o1, err := w.Want("x.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o1.End()
		l1 := make(chan error, 1)
		go func() { l1 <- o1.Load(context.Background()) }()
		g.waitEntered(t, w.cfg.Root+"/x.go")
		// 2 (middle): line 2
		o2, err := w.Want("x.go")
		if err != nil {
			t.Fatal(err)
		}
		defer o2.End()
		l2 := make(chan error, 1)
		go func() { l2 <- o2.Load(context.Background()) }()
		// 3 (newest): UI Open line 4
		if err := w.Open(s.h, "x.go", &wire.LineRange{From: 4, To: 4}); err != nil {
			t.Fatal(err)
		}
		// Person types in a.go so all three go to background.
		s.typeText("keep")
		close(gx)
		if err := s.pumpUntil(l1); err != nil {
			t.Fatal(err)
		}
		if err := s.pumpUntil(l2); err != nil {
			t.Fatal(err)
		}
		// Land middle (2) then oldest (1) after newest (4) already went to background.
		if err := o2.Show(s.h, &wire.LineRange{From: 2, To: 2}); err != nil {
			t.Fatal(err)
		}
		if err := o1.Show(s.h, &wire.LineRange{From: 1, To: 1}); err != nil {
			t.Fatal(err)
		}
		if !o1.Background() || !o2.Background() {
			t.Fatalf("expected both Background=true, got o1=%v o2=%v", o1.Background(), o2.Background())
		}
		if !w.showBackground(s.h) {
			t.Fatal("expected background open")
		}
		a, _ := w.FileEditor().Selection()
		if line := w.tabs["x.go"].doc.Buf.Snapshot().Text().OffsetToPoint(a).Line + 1; line != 4 {
			t.Fatalf("background jumped to line %d, want newest 4", line)
		}
	})
}

// Attack (fix1): Three hung opens cancelled one by one with esc.
func TestR96AttackEscCancelsThreeHungOpens(t *testing.T) {
	w, g, s := gatedWorkspace(t, r96Files())
	gx, gy, gz := g.gate(w.cfg.Root+"/x.go"), g.gate(w.cfg.Root+"/y.go"), g.gate(w.cfg.Root+"/z.go")
	defer close(gx)
	defer close(gy)
	defer close(gz)

	for _, name := range []string{"x.go", "y.go", "z.go"} {
		if err := w.Open(s.h, name, nil); err != nil {
			t.Fatal(err)
		}
		g.waitEntered(t, w.cfg.Root+"/"+name)
	}
	s.frame()

	for i, want := range []string{"z.go", "y.go", "x.go"} {
		w.Event(s.h, port.Stroke{Key: port.KeyEscape})
		s.frame()
		if m := w.Message(); !strings.Contains(m, "cancelled") || !strings.Contains(m, want) {
			t.Fatalf("esc %d: msg=%q, want cancelled %s", i+1, m, want)
		}
	}
	w.mu.Lock()
	remaining := len(w.pending)
	w.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("after three esc presses: %d pending remain", remaining)
	}
}

// Attack (fix2): closing a backgrounded tab clears its w.bgByPath entry so
// reopening it later has no stale target, while other backgrounded tabs keep theirs.
func TestR96AttackCloseBgTabClearsEntry(t *testing.T) {
	files := map[string]string{
		"a.go": "a1\na2\na3\na4\n",
		"x.go": "x1\nx2\nx3\nx4\n",
		"y.go": "y1\ny2\ny3\ny4\n",
	}
	w, g, s := gatedWorkspace(t, files)
	gx, gy := g.gate(w.cfg.Root+"/x.go"), g.gate(w.cfg.Root+"/y.go")

	if err := w.Open(s.h, "x.go", &wire.LineRange{From: 3, To: 3}); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/x.go")
	if err := w.Open(s.h, "y.go", &wire.LineRange{From: 4, To: 4}); err != nil {
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/y.go")

	s.typeText("keep")
	close(gx)
	s.until("x.go loaded", func() bool { s.frame(); return w.tabs["x.go"] != nil })
	close(gy)
	s.until("y.go loaded", func() bool { s.frame(); return w.tabs["y.go"] != nil })
	s.settle()

	if err := w.closeTabNow(s.h, w.tabs["x.go"], true); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.bgByPath["x.go"]; ok {
		t.Fatal("closing backgrounded x.go tab left stale entry in w.bgByPath")
	}
	if _, ok := w.bgByPath["y.go"]; !ok {
		t.Fatal("closing x.go unexpectedly cleared y.go from w.bgByPath")
	}

	// Reopen x.go with no line range: must land on line 1, not stale line 3.
	if err := w.Open(s.h, "x.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("x.go reopened", func() bool { s.frame(); return w.Summary().File == "x.go" })
	a, _ := w.FileEditor().Selection()
	if line := w.tabs["x.go"].doc.Buf.Snapshot().Text().OffsetToPoint(a).Line + 1; line != 1 {
		t.Fatalf("reopened x.go landed on line %d, want 1", line)
	}

	// Switching to y.go must still apply its line 4 target.
	if !w.switchTab(s.h, w.tabs["y.go"]) {
		t.Fatal("switchTab(y.go) returned false")
	}
	a, _ = w.FileEditor().Selection()
	if line := w.tabs["y.go"].doc.Buf.Snapshot().Text().OffsetToPoint(a).Line + 1; line != 4 {
		t.Fatalf("y.go landed on line %d, want 4", line)
	}
}

// Attack (fix2): opening a comment box, receiving a late-landing open, and then
// submitting or cancelling the comment box works cleanly.
func TestR96AttackCommentBoxSurvivesLateOpenAndSubmitsOrCancels(t *testing.T) {
	files := map[string]string{
		"a.go": "line1\nline2\nline3\n",
		"x.go": "x1\nx2\n",
	}
	for _, tc := range []struct {
		name   string
		submit bool
	}{
		{"submit", true},
		{"cancel", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, g, s := gatedWorkspace(t, files)
			s.frame()
			gx := g.gate(w.cfg.Root + "/x.go")
			if err := w.Open(s.h, "x.go", &wire.LineRange{From: 2, To: 2}); err != nil {
				t.Fatal(err)
			}
			g.waitEntered(t, w.cfg.Root+"/x.go")
			if !w.Run(s.h, CmdComment) {
				t.Fatal("CmdComment did not run")
			}
			s.frame()
			if w.comp == nil {
				t.Fatal("comment box did not open")
			}
			close(gx)
			s.until("x.go loaded", func() bool { s.frame(); return !w.Loading() })
			s.settle()
			if w.comp == nil {
				t.Fatal("late open closed the comment box")
			}
			if tc.submit {
				s.typeText("note")
				w.Event(s.h, port.Stroke{Key: port.KeyEnter})
				s.frame()
				if w.comp != nil {
					t.Fatal("comment box did not close on submit")
				}
				if w.Summary().Comments != 1 {
					t.Fatalf("Comments = %d, want 1", w.Summary().Comments)
				}
			} else {
				w.Event(s.h, port.Stroke{Key: port.KeyEscape})
				s.frame()
				if w.comp != nil {
					t.Fatal("comment box did not close on esc")
				}
				if w.Summary().Comments != 0 {
					t.Fatalf("Comments = %d, want 0", w.Summary().Comments)
				}
			}
			if w.Summary().File != "a.go" {
				t.Fatalf("shown file = %q, want a.go", w.Summary().File)
			}
		})
	}
}
