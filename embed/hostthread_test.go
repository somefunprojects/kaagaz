package embed

import (
	"context"
	"io"
	"reflect"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// hostThreadCalls is every exported method of *Editor, called as a host
// would. TestNoEntryPointBlocksHostThread fails when a method is missing:
// a new entry point must be added here (and must not block the host's UI
// thread: doc.go, "Threading").
var hostThreadCalls = map[string]func(ed *Editor){
	"Open":          func(ed *Editor) { _ = ed.Open("b.go", Lines{From: 1, To: 1}) },
	"Fail":          func(ed *Editor) { ed.Fail(&PanicError{What: "a host-thread test", Value: "x", Stack: []byte("s")}) },
	"SetLookupMode": func(ed *Editor) { ed.SetLookupMode(LookupIndex) },
	"StopLookups":   func(ed *Editor) { ed.StopLookups() },
	"LookupStatus":  func(ed *Editor) { _ = ed.LookupStatus() },
	"Reveal":        func(ed *Editor) { _ = ed.Reveal("a.go", Lines{}) },
	"FileChanged":   func(ed *Editor) { _ = ed.FileChanged("a.go") },
	"Reload":        func(ed *Editor) { _ = ed.Reload("a.go") }, // never waits for the view or the store
	"Send":          func(ed *Editor) { _ = ed.Send() },
	"BatchErr":      func(ed *Editor) { _ = ed.BatchErr("no-such-batch") },
	"BatchStates":   func(ed *Editor) { _ = ed.BatchStates() },
	"Ready":         func(ed *Editor) { ed.Ready() },
	"Turn":          func(ed *Editor) { _ = ed.Turn("no-such-batch", TurnDone, "") },
	"Unsaved":       func(ed *Editor) { _ = ed.Unsaved() },
	"Attach":        func(ed *Editor) { _ = ed.Attach(1) },
	"SetFrame":      func(ed *Editor) { ed.SetFrame(1, 2, 300, 200) },
	"SetScale":      func(ed *Editor) { ed.SetScale(2) },
	"SetHidden":     func(ed *Editor) { ed.SetHidden(true); ed.SetHidden(false) },
	"Focus":         func(ed *Editor) { ed.Focus() },
	"Restore":       func(ed *Editor) { ed.Restore() },
	"Blur":          func(ed *Editor) { ed.Blur() },
	"Focused":       func(ed *Editor) { _ = ed.Focused() },
	"Closing":       func(ed *Editor) { _ = ed.Closing() },
	"State":         func(ed *Editor) { _ = ed.State() },
	"Done":          func(ed *Editor) { _ = ed.Done() },
	"Err":           func(ed *Editor) { _ = ed.Err() },
	"Commands":      func(ed *Editor) { _ = ed.Commands() },
	"Unbound":       func(ed *Editor) { _ = ed.Unbound() },
	"Retired":       func(ed *Editor) { _ = ed.Retired() },
	"Lost":          func(ed *Editor) { _ = ed.Lost() },
	"Run":           func(ed *Editor) { _ = ed.Run(CmdComment); _ = ed.Run(CmdSave) },
	"SetCapture":    func(ed *Editor) { ed.SetCapture(true); ed.SetCapture(false) },
	"Capturing":     func(ed *Editor) { _ = ed.Capturing() },
	"SetLook":       func(ed *Editor) { _ = ed.SetLook(view.DefaultTheme(false)) },
	"Look":          func(ed *Editor) { _, _ = ed.Look() },
	"Serve": func(ed *Editor) {
		_ = ed.Serve(context.Background(), inproc.Listen("hostthread"), ServeOptions{})
	},
	"Show": func(ed *Editor) {
		_, _ = ed.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go"}})
	},
	"Close":        func(ed *Editor) { ed.Close() },
	"CloseDiscard": func(ed *Editor) { ed.CloseDiscard() },
	"SaveAll":      func(ed *Editor) { _, _ = ed.SaveAll(context.Background()) },
	"DiscardAll":   func(ed *Editor) { _, _ = ed.DiscardAll(context.Background()) },
	"RequestClose": func(ed *Editor) { ed.RequestClose() },
	"RequestSleep": func(ed *Editor) { ed.RequestSleep() },
	"Sleep":        func(ed *Editor) { _ = ed.Sleep() },
	"WritePNG":     func(ed *Editor) { _ = ed.WritePNG(io.Discard) },
}

// TestNoEntryPointBlocksHostThread calls every Editor method as from the
// host's UI thread while that thread is the one others wait for, with no
// display: the macOS shape of the bug where a Fyne check's OnChanged
// called SetCapture and the app hung (Gio's Window.Invalidate on the main
// thread deadlocks). Two hazards at once, as on macOS:
//   - the view's wake needs the host's UI thread (hostUI held by the
//     caller: Gio's wakeup runs on the main thread), so a wake made on the
//     caller's own goroutine deadlocks;
//   - the view's UI goroutine is parked waiting on the host's UI thread
//     (Gio's event delivery waits for the frame), so an entry point that
//     waits for the view deadlocks.
//
// Each call has a deadline; a hang is a failure with every stack.
func TestNoEntryPointBlocksHostThread(t *testing.T) {
	var names []string
	typ := reflect.TypeOf(&Editor{})
	for i := 0; i < typ.NumMethod(); i++ {
		name := typ.Method(i).Name
		if _, ok := hostThreadCalls[name]; !ok {
			t.Errorf("Editor.%s is exported but not in hostThreadCalls: add it (and keep it from blocking the host's UI thread)", name)
		}
		names = append(names, name)
	}
	for name := range hostThreadCalls {
		if _, ok := typ.MethodByName(name); !ok {
			t.Errorf("hostThreadCalls lists %s, which Editor no longer has", name)
		}
	}
	sort.Strings(names)

	for _, name := range names {
		call := hostThreadCalls[name]
		if call == nil {
			continue
		}
		t.Run(name, func(t *testing.T) {
			var hostUI sync.Mutex // held: the host's UI thread is busy (in a callback)
			r := newRig(t, Options{Root: localRoot(t)})
			// The view's wake, as on macOS: it needs the host's UI thread.
			r.sf.c.(port.Wakeable).SetWake(func() {
				hostUI.Lock()
				hostUI.Unlock() //nolint:staticcheck // only waits for the thread
				select {
				case r.sf.wake <- struct{}{}:
				default:
				}
			})
			r.open("a.go", Lines{})

			hostUI.Lock()
			parked, release := make(chan struct{}), make(chan struct{})
			go r.sf.on(func(port.Client, port.Host) { close(parked); <-release })
			<-parked
			done := make(chan struct{})
			go func() {
				r.sf.mainG.Store(uint64(goid()))
				defer r.sf.mainG.Store(0)
				call(r.ed)
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				buf := make([]byte, 1<<20)
				buf = buf[:runtime.Stack(buf, true)]
				t.Errorf("Editor.%s blocked the host's UI thread for 3 s; goroutines:\n%s", name, buf)
			}
			close(release)
			hostUI.Unlock()
			<-done
		})
	}
}
