//go:build darwin || cgo

package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/somefunprojects/kaagaz/internal/closegate"
	"github.com/somefunprojects/kaagaz/internal/display"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func windowMain() {
	v := defineWindowFlags(flag.CommandLine)
	family, size, nosys, wrap, wrapIndent, spin, shots, bench, bare, demo, text, live, fresh, drop, delay, base, listen, agent, acpCmd, keysFlag := v.family, v.size, v.nosys, v.wrap, v.wrapIndent, v.spin, v.shots, v.bench, v.bare, v.demo, v.text, v.live, v.fresh, v.drop, v.delay, v.base, v.listen, v.agent, v.acpCmd, v.keysFlag
	flag.Parse()
	keys, err := windowKeys(*keysFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "kgz:", err)
		os.Exit(2)
	}
	sys := !*nosys
	font := port.FontSpec{Family: *family, Weight: 400, Size: float32(*size)}
	if *agent != "demo" && *agent != "host" {
		fmt.Fprintln(os.Stderr, "kgz: -agent is demo or host")
		os.Exit(2)
	}
	lf := loopFlags{font: font, sys: sys, fresh: *fresh, drop: *drop, delay: *delay, base: *base, listen: *listen, host: *agent == "host", keys: keys}
	if *acpCmd != "" {
		if lf.host || *demo || *shots != "" || *bench || *bare {
			fmt.Fprintln(os.Stderr, "kgz: -acp is for the loop window; not with -agent host, -demo, -shots, -bench or -bare")
			os.Exit(2)
		}
		ag, err := newACPAgent(*acpCmd)
		if err != nil {
			fmt.Fprintln(os.Stderr, "kgz:", err)
			os.Exit(2)
		}
		lf.acp = ag
	}
	if flag.NArg() > 1 || ((*bench || *bare) && flag.NArg() != 1) {
		fmt.Fprintln(os.Stderr, "usage: kgz [flags] [FILE]   (kgz -h lists the flags; -bench and -bare need FILE)")
		os.Exit(2)
	}
	switch {
	case *demo:
		if err := runDemo(*shots, *text, *live, lf); err != nil {
			display.Fatalf("demo: %v", err)
		}
		return
	case *shots != "" && flag.NArg() == 0:
		if err := runDemo(*shots, *text, false, lf); err != nil {
			display.Fatalf("shots: %v", err)
		}
		return
	case flag.NArg() == 0 || !(*shots != "" || *bench || *bare):
		display.Fatalf("%v", runLoop(flag.Arg(0), lf))
	}
	path := flag.Arg(0)
	// The one place that picks where files live. Everything below reaches
	// them through this store.
	var store filestore.Store = filestore.Local{}
	if *shots != "" || *bench {
		data, _, err := store.Read(context.Background(), path)
		if err != nil {
			display.Fatalf("%v", err)
		}
		if *shots != "" {
			err = runShots(*shots, string(data), font, sys)
		} else {
			err = runBench(path, string(data), font, sys)
		}
		if err != nil {
			display.Fatalf("%v", err)
		}
		return
	}
	doc, err := view.OpenDocument(context.Background(), store, path, buffer.Options{})
	if err != nil {
		display.Fatalf("%v", err)
	}
	ed := view.NewEditor(doc, font)
	ed.Continuous = *spin
	ed.Wrap, ed.WrapIndent = *wrap, *wrapIndent
	b := newBareKeys(ed, keys)
	quitOnSignal(nil)
	err = giosurface.Main(b, b.options(doc, "kaagaz: "+path, sys))
	display.Fatalf("%v", err)
}

// bare is -bare's window: the text view and the size keys (R78).
type bare struct {
	*view.Editor
	size, start float32
	keys        ui.Keymap   // the window's keys (-keys): its size keys
	text        view.Source // its text view's table, under the demo keys
	ime         *view.IMEGate
	// gate is the window's close gate (R98): its input and the document's
	// flights pass it; MayClose's check shuts it (bareCloser).
	gate   *closegate.Gate
	closer *bareCloser // options' (nil before)
}

// TextInput is the platform's client: a window's gate, which reaches the
// editor only by identity and never by the platform's offsets (design 18).
// The Editor's own port methods stay for code. Its edits pass the close
// gate (R98).
func (b *bare) TextInput() port.TextInputClient { return gatedText{b.ime, b.gate} }

// gatedText is a text input whose state changes pass the close gate.
type gatedText struct {
	port.TextInputClient
	g *closegate.Gate
}

func (t gatedText) ReplaceText(a, b int, s string) {
	if t.g.Enter() {
		defer t.g.Leave()
		t.TextInputClient.ReplaceText(a, b, s)
	}
}

func (t gatedText) SetSelection(a, b int) {
	if t.g.Enter() {
		defer t.g.Leave()
		t.TextInputClient.SetSelection(a, b)
	}
}

func (t gatedText) SetMarkedRange(a, b int) {
	if t.g.Enter() {
		defer t.g.Leave()
		t.TextInputClient.SetMarkedRange(a, b)
	}
}

func newBare(ed *view.Editor) *bare { return newBareKeys(ed, nil) }

// newBareKeys is -bare's window of ed under keys (nil: dt's own). The demo
// keys (F2, F3, F4, cmd-alt-Z) are this window's above the text view's
// table under dt's own keys only: each is a real key of both presets.
func newBareKeys(ed *view.Editor, keys *ui.Keymap) *bare {
	km := ui.StandaloneKeymap()
	srcs := []view.Source{view.DemoKeymap}
	if keys != nil {
		km, srcs = *keys, nil
	}
	b := &bare{Editor: ed, size: ed.Theme.Code.Size, start: ed.Theme.Code.Size, keys: km, text: km.Text(), gate: closegate.New()} // resolved: 0 is the default's
	b.ime = view.NewIMEGate(func() (*view.Editor, *view.List) { return ed, nil })
	in, err := view.NewKeymapLayer(append(srcs, b.text)...)
	if err != nil {
		panic(err) // the tables are checked by ui's tests
	}
	ed.Input = in
	return b
}

func (b *bare) Event(h port.Host, e port.Event) {
	if !b.gate.Enter() {
		return // R98: the close decided; nothing changes from now
	}
	defer b.gate.Leave()
	if k, ok := e.(port.Stroke); ok {
		if size, ok := b.keys.Zoom(k, b.size, b.start); ok {
			b.CancelUndo()
			b.ForgetPainted()
			b.size = size
			h.Invalidate()
			return
		}
	}
	b.Editor.Event(h, e)
}

func (b *bare) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	if b.size != b.Font.Size {
		th := b.Theme
		th.Code.Size = b.size
		b.SetTheme(th)
	}
	b.Editor.Frame(h, f, c, s)
	if b.closer != nil {
		b.closer.frame() // a close that waited for a save goes on, or says why not (R97)
	}
}

// bareOptions are the options of the -bare window. Its clean exit closes
// the document as the loop's window closes its workspace: a save in flight
// finishes, and what saves left beside the file is moved out of the user's
// tree (R35 bound 2; view.Document.Close).
func bareOptions(ed *view.Editor, doc *view.Document, title string, sys bool) giosurface.Options {
	return newBare(ed).options(doc, title, sys)
}

// options are the options of the window b of doc.
func (b *bare) options(doc *view.Document, title string, sys bool) giosurface.Options {
	ed := b.Editor
	opts := giosurface.Options{Title: title, Width: 1100, Height: 800, SystemFonts: sys}
	c := &bareCloser{ed: ed, doc: doc, gate: b.gate, text: b.text, quit: func() { giosurface.Quit() }}
	b.closer = c
	doc.SetGate(b.gate) // its saves, reloads and merges start through the gate (R98)
	opts.OnClose = func() {
		doc.WaitSave()
		ed.Close()
		doc.Close()
		if why := doc.SaveFailure(); why != "" {
			display.Logf("closing: %s not saved: %s", doc.Path, why) // a signal's close, which asks nothing (R85b)
		}
	}
	opts.MayClose = c.mayClose
	return opts
}

// bareCloser is -bare's close. R85b: -bare has no input slot for the
// prompt, so a close with unsaved text closes nothing and says why in the
// status strip, every time; nothing is ever discarded by closing it. R97:
// a save under way (or asked behind a merge) is unsaved until its outcome
// is known: the close waits and says "saving bare.txt…"; once it is
// saved the window closes by itself, and a failure says why and keeps it
// open. R98: the close's check goes through the window's gate, which then
// drops every key and flight until the window has closed.
type bareCloser struct {
	ed      *view.Editor
	doc     *view.Document
	gate    *closegate.Gate
	text    view.Source
	quit    func() // giosurface.Quit
	waiting bool   // a close waits for a save's outcome (UI goroutine)
}

func (c *bareCloser) clean() bool { return ui.FileState{State: c.doc.CloseState()}.Clean() }

// mayClose is the window's MayClose (UI goroutine, no event or frame
// beside it).
func (c *bareCloser) mayClose() bool {
	if c.gate.Decided() {
		if c.clean() {
			return true
		}
		c.gate.Reset() // changed past the gate (not from the window): ask again
	}
	if c.gate.Check(c.clean) {
		return true
	}
	name := display.SafeLine(filepath.Base(c.doc.Path))
	cs := c.doc.CloseState()
	switch why := c.doc.SaveFailure(); {
	case cs.Writing || cs.Flight == view.FlightSave:
		c.waiting = true
		c.ed.Say(fmt.Sprintf("Saving %s… the window closes once it is saved", name))
	case cs.Flight != view.FlightNone:
		c.waiting = true
		c.ed.Say(fmt.Sprintf("Cannot close yet: %s is being read from disk — it closes once that ends, if nothing is unsaved", name))
	case why != "" && cs.Unsaved():
		c.waiting = false
		c.ed.Say(fmt.Sprintf("Cannot close: %s not saved: %s — save (%s) again or undo first", name, display.SafeLine(why), saveKeyName(c.text)))
	default:
		c.waiting = false
		c.ed.Say(fmt.Sprintf("Cannot close: %s has unsaved changes — save (%s) or undo first", name, saveKeyName(c.text)))
	}
	return false
}

// frame: a close that waited for an outcome goes on once nothing runs and
// the document is clean (the quit asks mayClose, whose check passes), or
// says why not. UI goroutine.
func (c *bareCloser) frame() {
	if !c.waiting {
		return
	}
	if cs := c.doc.CloseState(); cs.Writing || cs.Flight != view.FlightNone {
		return
	}
	c.waiting = false
	if c.clean() {
		c.quit()
		return
	}
	c.mayClose() // says why
}

// saveKeyName is the -bare window's save key as the person reads it (cmd-S),
// under the demo keys and text, the text view's table.
func saveKeyName(text view.Source) string {
	for _, src := range []view.Source{view.DemoKeymap, text} {
		for _, b := range src.Bindings {
			if b.Command == "file.save" {
				k := b.Keys
				return k[:len(k)-1] + strings.ToUpper(k[len(k)-1:])
			}
		}
	}
	return "file.save"
}

// quitOnSignal makes SIGTERM, SIGINT and SIGHUP a clean exit of the window
// that giosurface.Main is about to open: the window closes, its OnClose
// runs (drafts kept, saves finished, the
// -acp agent ended), the process exits. Before the window is up, onClose
// (that same OnClose; nil for none) runs and the process exits. A second
// SIGTERM or SIGINT ends the process as it would have; a SIGHUP never does:
// closing the terminal sends two (zsh's and the kernel's), one quit.
func quitOnSignal(onClose func()) {
	display.LogWithoutWaiting() // from here a quit can come, and may wait for whoever is logging
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		<-ch
		// The next of these is not ours to catch. SIGHUP stays ch's, where
		// nobody reads it again.
		signal.Reset(syscall.SIGTERM, syscall.SIGINT)
		if !giosurface.Quit() {
			// no window yet: nothing to close but what was opened for it
			if onClose != nil {
				onClose()
			}
			os.Exit(1)
		}
	}()
}

// windowKeys is the keymap -keys names: nil for none (dt's own keys).
func windowKeys(name string) (*ui.Keymap, error) {
	var p ui.Preset
	switch name {
	case "":
		return nil, nil
	case "vscode":
		p = ui.PresetVSCode
	case "jetbrains":
		p = ui.PresetJetBrains
	default:
		return nil, fmt.Errorf("-keys is vscode or jetbrains, not %q", name)
	}
	k, err := ui.WindowKeymap(p)
	if err != nil {
		return nil, err
	}
	return &k, nil
}
