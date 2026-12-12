package embed

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// When two files have unsaved edits and the tab-close confirmation prompt is
// open on one of them (e.g. after cmd-W), Editor.Close promises to save every
// open file with unsaved edits and report any that could not be saved.
func TestNeonCloseSavesAllDirtyFilesWhileClosePromptOpen(t *testing.T) {
	const origA = "package a\n\nfunc A() {}\n"
	const origB = "package b\n\nfunc B() {}\n"
	st := newMemStore(map[string]string{
		"/mem/ws/a.go": origA,
		"/mem/ws/b.go": origB,
	})
	r := newRig(t, Options{Root: "/mem/ws", Store: st})

	// Edit b.go so it has unsaved changes.
	r.open("b.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// edited b\n")
	r.state("b.go dirty", func(s State) bool { return s.Dirty && s.Path == "b.go" })

	// Open and edit a.go so both files are dirty, with a.go shown.
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// edited a\n")
	r.state("both dirty", func(s State) bool { return s.Unsaved == 2 && s.Path == "a.go" })

	// Press cmd-W on a.go to open the unsaved-edits close prompt.
	r.sf.spec("cmd-W")
	waitFor(t, "close prompt open", func() bool {
		var prompt string
		r.sf.on(func(port.Client, port.Host) {
			if ws := r.ed.cl.ws.Load(); ws != nil {
				prompt = ws.ModalText()
			}
		})
		return prompt != ""
	})

	// R95: SaveAll, then Close: every dirty file must be saved (or reported unsaved).
	rep := r.saveAllClose()

	if rep.err != nil {
		t.Fatalf("Close returned error: %v", rep.err)
	}
	if len(rep.unsaved) != 0 {
		t.Fatalf("Close left Unsaved = %v", rep.unsaved)
	}
	gotA := st.get("/mem/ws/a.go")
	gotB := st.get("/mem/ws/b.go")
	if !strings.Contains(gotA, "// edited a") {
		t.Fatalf("a.go edits were lost on disk: %q", gotA)
	}
	if !strings.Contains(gotB, "// edited b") {
		t.Fatalf("b.go edits were silently lost on disk (Err was nil, Unsaved was empty); disk has:\n%s", gotB)
	}
}

// holdingSurface wraps fakeSurface so Close() can hold Done() open while a
// native view is still tearing down, letting us deliver late events and
// callbacks after Editor.Close has begun.
type holdingSurface struct {
	*fakeSurface
	release chan struct{}
	done    chan struct{}
	once    sync.Once
}

func (s *holdingSurface) Close() {
	s.once.Do(func() {
		go func() {
			<-s.release
			s.fakeSurface.Close()
			<-s.fakeSurface.Done()
			close(s.done)
		}()
	})
}

func (s *holdingSurface) Done() <-chan struct{} { return s.done }

// Once Close has begun, the editor must handle no further events and call no
// host callbacks.
func TestNeonCloseDropsEventsAndCallbacksOnceBegun(t *testing.T) {
	const orig = "package a\n\nfunc A() {}\n"
	st := newMemStore(map[string]string{"/mem/ws/a.go": orig})

	var (
		closed       atomic.Bool
		hostKeyCalls atomic.Int32
		focusCalls   atomic.Int32
		outCalls     atomic.Int32
		pressCalls   atomic.Int32
		hs           *holdingSurface
	)

	mk := func(c port.Client, o surfaceOptions) (surface, error) {
		base, err := (&fakeMaker{}).make(c, o)
		if err != nil {
			return nil, err
		}
		hs = &holdingSurface{
			fakeSurface: base.(*fakeSurface),
			release:     make(chan struct{}),
			done:        make(chan struct{}),
		}
		return hs, nil
	}

	var evMu sync.Mutex
	var opened bool
	ed, err := newEditor(Options{
		Root:  "/mem/ws",
		Store: st,
		HostKey: func(KeyPress) bool {
			if closed.Load() {
				hostKeyCalls.Add(1)
			}
			return false
		},
		OnFocus: func(bool, FocusCause) {
			if closed.Load() {
				focusCalls.Add(1)
			}
		},
		OnFocusOut: func(bool) {
			if closed.Load() {
				outCalls.Add(1)
			}
		},
		OnHostPress: func() {
			if closed.Load() {
				pressCalls.Add(1)
			}
		},
		OnEvent: func(ev Event) {
			if ev.Kind == EvOpened {
				evMu.Lock()
				opened = true
				evMu.Unlock()
			}
		},
	}, mk)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go opened", func() bool {
		evMu.Lock()
		defer evMu.Unlock()
		return opened
	})

	// Begin Close. The native surface is still tearing down (Done not closed yet).
	closed.Store(true)
	closeOK(t, ed)

	// Deliver text input and a key event after Close has returned.
	hs.typeText("AFTER_CLOSE")
	hs.spec("cmd-F")

	// Deliver surface callbacks after Close has returned.
	if hs.opts.HostKey != nil {
		hs.opts.HostKey(KeyPress{Code: 40, Mods: ModCmd, Chars: "k"})
	}
	if hs.opts.OnFocus != nil {
		hs.opts.OnFocus(false, FocusLost)
	}
	if hs.opts.OnFocusOut != nil {
		hs.opts.OnFocusOut(false)
	}
	if hs.opts.OnHostPress != nil {
		hs.opts.OnHostPress()
	}

	close(hs.release)
	<-ed.Done()

	if got := st.get("/mem/ws/a.go"); strings.Contains(got, "AFTER_CLOSE") {
		t.Errorf("editor handled text input after Close began and saved it to disk: %q", got)
	}
	if n := hostKeyCalls.Load(); n > 0 {
		t.Errorf("HostKey called %d time(s) after Close began", n)
	}
	if n := focusCalls.Load(); n > 0 {
		t.Errorf("OnFocus called %d time(s) after Close began", n)
	}
	if n := outCalls.Load(); n > 0 {
		t.Errorf("OnFocusOut called %d time(s) after Close began", n)
	}
	if n := pressCalls.Load(); n > 0 {
		t.Errorf("OnHostPress called %d time(s) after Close began", n)
	}
}
