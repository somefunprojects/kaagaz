package embed

// Host-crash review (2026-11-26): the promise attacked is "nothing the
// editor does can take the host process down". Each test runs with
// strict off (as a host runs it: panics inside the workspace are caught
// there), so a panic that still escapes is one a host would die of. A
// test that panics the test binary is the finding.

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view"
)

// hcLax runs the test as a host runs the editor: no strict panics.
func hcLax(t *testing.T) {
	t.Helper()
	was := strict.Load()
	strict.Store(false)
	t.Cleanup(func() { strict.Store(was) })
}

// hcEveryMethod calls every exported Editor method with odd arguments.
func hcEveryMethod(e *Editor) {
	nan := float32(math.NaN())
	_ = e.Open("a.go", Lines{From: 3, To: 1})
	_ = e.Reveal("/nonexistent/x.go", Lines{From: -4, To: math.MaxInt})
	_ = e.Open("", Lines{})
	_ = e.Open("..", Lines{})
	_ = e.FileChanged("a.go")
	_ = e.FileChanged("")
	_ = e.Send()
	e.Ready()
	_ = e.Turn("", TurnStarted, "")
	_ = e.Turn("nope", Turn(99), "x")
	_ = e.Unsaved()
	_ = e.Attach(0)
	e.SetFrame(-10, -10, -1, -1)
	e.SetFrame(nan, nan, nan, nan)
	e.SetFrame(0, 0, 0, 0)
	e.SetFrame(0, 0, float32(math.Inf(1)), 1e30)
	e.SetScale(-1)
	e.SetScale(nan)
	e.SetHidden(true)
	e.SetHidden(false)
	e.Focus()
	e.Restore()
	e.Blur()
	_ = e.Focused()
	_ = e.State()
	_ = e.Commands()
	_ = e.Unbound()
	_ = e.Lost()
	_ = e.Run("")
	_ = e.Run("no.such.command")
	e.SetCapture(true)
	e.SetCapture(false)
	_ = e.Capturing()
	_ = e.SetLook(view.Theme{})
	e.SetLookupMode(LookupMode(77))
	e.StopLookups()
	_ = e.LookupStatus()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	_, _ = e.SaveAll(ctx)
	_, _ = e.DiscardAll(ctx)
	cancel()
	e.RequestClose()
	e.RequestSleep()
	_ = e.Err()
	_ = e.Done()
}

// After Close, Sleep or CloseDiscard every method, from many goroutines at
// once, must return (an error at most), never panic.
func TestZZHostCrashEveryMethodAfterEnd(t *testing.T) {
	hcLax(t)
	for _, end := range []string{"close", "sleep", "discard"} {
		t.Run(end, func(t *testing.T) {
			r := newRig(t, Options{Root: localRoot(t), StateDir: t.TempDir()})
			r.open("a.go", Lines{From: 2, To: 3})
			switch end {
			case "close":
				if err := r.ed.Close(); err != nil {
					t.Fatal(err)
				}
			case "sleep":
				if err := r.ed.Sleep(); err != nil {
					t.Fatal(err)
				}
			case "discard":
				r.sf.typeText("x")
				r.ed.CloseDiscard()
			}
			var wg sync.WaitGroup
			for range 8 {
				wg.Add(1)
				go func() { defer wg.Done(); hcEveryMethod(r.ed); _ = r.ed.Close(); r.ed.CloseDiscard(); _ = r.ed.Sleep() }()
			}
			wg.Wait()
			select {
			case <-r.ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("Done never closed")
			}
		})
	}
}

// Every method raced against a Close and an Open on a live editor (the host
// calling from its UI thread and from goroutines at once).
func TestZZHostCrashEveryMethodRacingClose(t *testing.T) {
	hcLax(t)
	for range 5 {
		r := newRig(t, Options{Root: localRoot(t), StateDir: t.TempDir()})
		var wg sync.WaitGroup
		for i := range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if i == 3 {
					time.Sleep(time.Duration(i) * time.Millisecond)
					r.ed.CloseDiscard()
					return
				}
				hcEveryMethod(r.ed)
			}()
		}
		wg.Wait()
		r.ed.CloseDiscard()
		<-r.ed.Done()
	}
}

// New with roots a host may pass by mistake: errors, never a crash, and an
// editor that New does return survives an Open and a Close.
func TestZZHostCrashNewOddRoots(t *testing.T) {
	hcLax(t)
	base := t.TempDir()
	file := filepath.Join(base, "file")
	os.WriteFile(file, []byte("x"), 0o644)
	locked := filepath.Join(base, "locked")
	os.MkdirAll(filepath.Join(locked, "sub"), 0o755)
	os.WriteFile(filepath.Join(locked, "a.go"), []byte("package a\n"), 0o644)
	os.Chmod(locked, 0)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	loop := filepath.Join(base, "loop")
	os.Symlink(loop, loop)
	roots := []string{
		filepath.Join(base, "missing"), file, locked, loop, "/", base + "/./", base + "/../" + filepath.Base(base),
	}
	for _, root := range roots {
		for _, stateDir := range []string{"", t.TempDir(), file, filepath.Join(locked, "state"), filepath.Join(base, "missing", "state")} {
			m := &fakeMaker{}
			ed, err := newEditor(Options{Root: root, StateDir: stateDir, OnEvent: func(Event) {}}, m.make)
			if err != nil {
				continue
			}
			_ = ed.Attach(1)
			_ = ed.Open("a.go", Lines{From: 1, To: 1})
			_ = ed.Open(root, Lines{})
			time.Sleep(20 * time.Millisecond)
			ed.CloseDiscard()
			select {
			case <-ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatalf("root %q state %q: Done never closed", root, stateDir)
			}
		}
	}
}

// A damaged or hostile StateDir/session.json (another build, a sync tool, a
// person editing it) must not crash the editor that reads it: its values
// reach the workspace on the view's goroutine, where nothing recovers.
func TestZZHostCrashSessionFileValues(t *testing.T) {
	hcLax(t)
	tab := func(path string, line, col, top int, text string) map[string]any {
		return map[string]any{"path": path, "line": line, "col": col, "top": top, "text": text}
	}
	big, small := math.MaxInt, math.MinInt
	cases := map[string]any{
		"extremes": map[string]any{"version": 1, "sides": []any{
			map[string]any{"active": big, "tabs": []any{tab("a.go", big, big, small, "x"), tab("b.go", small, small, big, "")}},
			map[string]any{"active": small, "tabs": []any{tab("a.go", small, big, big, "package a"), tab("b.go", big, small, small, "\xff\xfe")}},
		}, "focus": 1, "bottom": true, "share": 0.5, "reviewSide": big, "reviewIndex": small},
		"dot paths": map[string]any{"version": 1, "sides": []any{
			map[string]any{"active": 0, "tabs": []any{tab(".", 0, 0, 0, ""), tab("a.go", 1, 1, 1, "")}},
			map[string]any{"active": 0, "tabs": []any{tab(".", 0, 0, 0, ""), tab("sub", 0, 0, 0, "")}},
		}, "focus": 1, "reviewSide": 0, "reviewIndex": -1, "review": false},
		"three sides": map[string]any{"version": 1, "sides": []any{
			map[string]any{"active": -7, "tabs": []any{}},
			map[string]any{"active": 3, "tabs": []any{tab("a.go", 0, 0, 0, ""), tab("a.go", 1, 0, 0, "")}},
			map[string]any{"active": 0, "tabs": []any{tab("b.go", 0, 0, 0, "")}},
		}, "focus": 1, "reviewSide": 1, "reviewIndex": big},
	}
	for name, sess := range cases {
		t.Run(name, func(t *testing.T) {
			root := localRoot(t)
			os.MkdirAll(filepath.Join(root, "sub"), 0o755)
			state := t.TempDir()
			data, _ := json.Marshal(sess)
			if err := os.WriteFile(filepath.Join(state, "session.json"), data, 0o644); err != nil {
				t.Fatal(err)
			}
			r := newRig(t, Options{Root: root, StateDir: state})
			r.sf.SetFrame(0, 0, 900, 700)
			// Let the reopen run and a few frames draw it.
			waitFor(t, "the reopen", func() bool { return r.ed.cl.ws.Load() != nil })
			time.Sleep(300 * time.Millisecond)
			r.sf.key(0, 0)
			_ = r.ed.Close()
		})
	}
}

// Two editors in one process on one root and one StateDir; one is closed
// while the other runs and opens; then the second closes.
func TestZZHostCrashTwoEditorsOneProcess(t *testing.T) {
	hcLax(t)
	root := localRoot(t)
	state := t.TempDir()
	for range 3 {
		a := newRig(t, Options{Root: root, StateDir: state})
		b := newRig(t, Options{Root: root, StateDir: state})
		a.open("a.go", Lines{From: 1, To: 2})
		_ = b.ed.Open("a.go", Lines{From: 2, To: 2})
		_ = b.ed.Open("b.go", Lines{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); a.ed.CloseDiscard() }()
		go func() { defer wg.Done(); hcEveryMethod(b.ed) }()
		wg.Wait()
		<-a.ed.Done()
		b.ed.CloseDiscard()
		<-b.ed.Done()
	}
}
