//go:build darwin || cgo

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/fileid"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/lookup/serve"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// loopFlags are the flags of the loop window.
type loopFlags struct {
	font        port.FontSpec
	sys         bool
	fresh, drop bool
	delay       time.Duration
	base        string     // the commit the session's worktree was created from (R25)
	listen      string     // the control socket ("" = a new one, "off" = none)
	host        bool       // batches go to the host's terminal (text-sink route), not the stand-in agent
	acp         *acpAgent  // -acp: batches go to this ACP agent, run as dt's child
	keys        *ui.Keymap // -keys: the window's keys (nil: dt's own)
}

// scratchDir is where the demo workspace lives between runs, so that a
// restart finds the comments, batches and marks of the run before.
func scratchDir() (string, error) {
	c, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(c, "kaagaz", "loop"), nil
}

// openScratch opens the loop on the demo workspace under dir: copies of a
// few files of this repository with a base commit of their own, made on
// first use (or again with fresh). Nothing in it is the repository itself,
// so the stand-in agent's edits dirty nothing.
func openScratch(dir string, fresh bool, o ui.LoopOptions, ag *acpAgent) (*ui.Loop, error) {
	root, state := filepath.Join(dir, "ws"), filepath.Join(dir, "state")
	if fresh {
		if err := os.RemoveAll(dir); err != nil {
			return nil, err
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		repo, _ := os.Getwd()
		if top, err := changeset.Top(repo); err == nil {
			repo = top
		}
		if err := os.RemoveAll(dir); err != nil {
			return nil, err
		}
		if _, err := ui.NewScratchWorkspace(root, ui.ScratchFiles(repo)); err != nil {
			return nil, err
		}
	}
	o.Root, o.StateDir = root, state
	if o.Open == "" {
		// a file of this repository, if its copy is there; else the sample
		o.Open = ui.Sample
		if _, err := os.Stat(filepath.Join(root, "port", "port.go")); err == nil {
			o.Open = "port/port.go"
		}
	}
	return openLoop(o, ag)
}

// openLoop opens the loop; with ag, on the ACP agent it starts on the
// working tree (closed again if the loop cannot open).
func openLoop(o ui.LoopOptions, ag *acpAgent) (*ui.Loop, error) {
	if ag != nil {
		p, err := ag.start(o.Root)
		if err != nil {
			return nil, err
		}
		o.Port = p
	}
	l, err := ui.OpenLoop(o)
	if err != nil {
		ag.close()
	}
	return l, err
}

// openReal opens the loop on the repository that holds path. Unless -base
// is set, the review base follows the merge base of HEAD and the repository's
// default branch (R25a). The stand-in agent then writes into that working
// tree: the owner asked for it by naming the file.
func openReal(path string, o ui.LoopOptions, ag *acpAgent) (*ui.Loop, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dir, open := filepath.Dir(abs), abs
	if fi, err := os.Stat(abs); err == nil && fi.IsDir() {
		// A directory: its working tree, showing the README if there is one.
		dir, open = abs, ""
	}
	top, err := changeset.Top(dir)
	if err != nil { // else a link from outside into a working tree (R73)
		if real, e := comments.Canonical(fileid.Real(abs)); e == nil {
			if open != "" {
				real = filepath.Dir(real)
			}
			top, err = changeset.Top(real)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s is not in a git repository (%w) — run kgz with no arguments for the demo workspace", path, err)
	}
	if open == "" {
		for _, name := range []string{"README.md", "README", "go.mod"} {
			if fi, err := os.Stat(filepath.Join(abs, name)); err == nil && fi.Mode().IsRegular() {
				open = filepath.Join(abs, name)
				break
			}
		}
		if open == "" {
			return nil, fmt.Errorf("%s is a directory with no README or go.mod — pass a file path", path)
		}
	}
	if real, err := comments.Canonical(fileid.Real(open)); err == nil { // as the root is (R73); a new file, by its real parent
		open = real // a path that cannot be resolved fails at the read
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	state, err := realStateDir(filepath.Join(cfg, "kaagaz", "loop"), top)
	if err != nil {
		return nil, err
	}
	o.Root, o.StateDir, o.Open = top, state, open
	if o.Base == "" {
		o.MergeBase = true
	}
	return openLoop(o, ag)
}

// realStateDir is the state directory of one repository under dir: its
// own marks file and comment sidecar. Two dt processes on two repositories
// then never write the same file (a shared marks.json lost the marks of
// one of them: each process replaces the whole file); two on the same
// repository are refused by the comment Book's lock.
func realStateDir(dir, top string) (string, error) {
	abs, err := comments.Canonical(top)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(abs))
	name := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, filepath.Base(abs))
	return filepath.Join(dir, name+"-"+hex.EncodeToString(sum[:6])), nil
}

// windowOptions are the options of a loop's window. The person's close
// with unsaved edits closes nothing: the workspace's prompt asks (R85b),
// and its answer ends the program (LoopOptions.Quit). Closing the window
// closes the loop before the process exits: a comment being typed is kept
// as a draft, saves in flight finish, the outbox stops.
func windowOptions(l *ui.Loop, title string, sys bool) giosurface.Options {
	return giosurface.Options{Title: title, Width: 1280, Height: 820, SystemFonts: sys, OnClose: func() {
		if err := l.Close(); err != nil {
			display.Logf("closing: %v", err)
		}
	}, MayClose: l.W.MayClose} // unsaved edits: the close modal asks (R95)
}

func (f loopFlags) options() ui.LoopOptions {
	// the close modal's answer ends the program as a signal does: OnClose, then exit (R95)
	return ui.LoopOptions{Font: f.font, AgentDelay: f.delay, DropFirst: f.drop, Base: f.base, Quit: func() { giosurface.Quit() }, Keys: f.keys}
}

// runLoop opens the window, and its control socket unless -listen off.
func runLoop(path string, f loopFlags) error {
	var l *ui.Loop
	var err error
	title := "kaagaz: "
	hub := wire.NewHub(nil)
	o := f.options()
	if f.host {
		o.Port = wire.TextRoute(hub)
	}
	if path == "" {
		dir, derr := scratchDir()
		if derr != nil {
			return derr
		}
		l, err = openScratch(dir, f.fresh, o, f.acp)
		title += "demo workspace"
	} else {
		l, err = openReal(path, o, f.acp)
		title += path
	}
	if err != nil {
		return err
	}
	defer f.acp.close() // giosurface.Main returned: no window came up
	opts := windowOptions(l, title, f.sys)
	if f.acp != nil {
		// the agent goes with the window, after the loop (whose outbox
		// stops first): every exit of the window runs OnClose
		closeLoop := opts.OnClose
		opts.OnClose = func() { closeLoop(); f.acp.close() }
	}
	if f.listen != "off" {
		addr, stop, err := serveControl(l, hub, f.listen)
		if err != nil {
			l.Close()
			return fmt.Errorf("control socket: %w", err)
		}
		fmt.Fprintf(os.Stderr, "kgz: listening on %s\n  in another terminal: export %s=%s; kgz open FILE:LINE\n", addr, sock.EnvSocket, addr)
		closeLoop := opts.OnClose
		opts.OnClose = func() { stop(); closeLoop() }
	}
	quitOnSignal(opts.OnClose)
	return giosurface.Main(l.W, opts)
}

// serveControl serves the loop's workspace as a wire.Editor on a Unix
// socket at path ("" = a new path in the user's socket directory). stop
// closes the socket and waits for the connections to end.
func serveControl(l *ui.Loop, hub *wire.Hub, path string) (addr string, stop func(), err error) {
	if path == "" {
		if path, err = sock.NewPath(); err != nil {
			return "", nil, err
		}
	}
	ln, err := sock.Listen(path)
	if err != nil {
		return "", nil, err
	}
	ctl := ui.NewControl(l.W, hub)
	ed, stopLookups := serve.Editor(ctl, ln.Addr())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	safego.Go("control socket", nil, func() {
		defer close(done)
		if err := wire.ServeListener(ctx, ln, ed, wire.Options{Peer: "kgz window"}); err != nil && ctx.Err() == nil {
			display.Logf("control socket: %v", err)
		}
	})
	return ln.Addr(), func() { cancel(); <-done; stopLookups() }, nil
}

// runDemo plays the demo script on a fresh scratch workspace in a temporary
// directory. Without live it runs on the offscreen surface (real fonts, no
// window), writes a picture of every marked step into shots if that is set,
// then closes everything, opens it again and checks that the comments,
// batches and marks are still there. With text it also writes a text frame
// of each of those steps into that directory (loop-NN-STEP.txt, next to the
// pictures when both name one directory); with text and no shots it runs on
// the text surface alone, no GPU. With live it plays in the real window at
// a pace one can follow and leaves the window open.
func runDemo(shots, text string, live bool, f loopFlags) error {
	dir, err := os.MkdirTemp("", "kgz-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	o := f.options()
	o.ManualAgent, o.DropFirst, o.Open = true, false, ui.Sample
	l, err := openScratch(dir, true, o, nil)
	if err != nil {
		return err
	}
	if live {
		l.W.Play(ui.DemoScript(l), 1100*time.Millisecond)
		go func() {
			defer func() { // a bug here must not end the window's process
				if r := recover(); r != nil {
					display.Logf("demo script watcher: %v", r)
				}
			}()
			for {
				time.Sleep(200 * time.Millisecond)
				if done, err := l.W.ScriptState(); done {
					if err != nil {
						display.Logf("demo script: %v", err)
					} else {
						display.Logf("demo script: every step passed; the window is yours")
					}
					l.StartAgent()
					return
				}
			}
		}()
		opts := windowOptions(l, "kaagaz: demo (scripted)", f.sys)
		quitOnSignal(opts.OnClose)
		return giosurface.Main(l.W, opts)
	}
	for _, d := range []string{shots, text} {
		if d != "" {
			if err := os.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}
	}
	off, err := newDemoSurface(l, shots, text, f.sys)
	if err != nil {
		return err
	}
	defer off.Release()
	n := 0
	shot := func(name string) error {
		if shots == "" && text == "" {
			return nil
		}
		n++
		if text != "" {
			p := filepath.Join(text, fmt.Sprintf("loop-%02d-%s.txt", n, name))
			if err := os.WriteFile(p, []byte(off.Text()), 0o644); err != nil {
				return err
			}
			fmt.Println(p)
		}
		if shots == "" {
			return nil
		}
		img, _, err := off.Render()
		if err != nil {
			return err
		}
		p := filepath.Join(shots, fmt.Sprintf("loop-%02d-%s.png", n, name))
		fh, err := os.Create(p)
		if err != nil {
			return err
		}
		if err := png.Encode(fh, img); err != nil {
			fh.Close()
			return err
		}
		fmt.Println(p)
		return fh.Close()
	}
	// a pace of 1 ns: a second frame at the same instant as the one that
	// ended a step (the text frame beside a picture) does not start the next
	l.W.Play(ui.DemoScript(l), time.Nanosecond)
	deadline := time.Now().Add(2 * time.Minute)
	for {
		off.Frame(time.Now())
		if name := l.W.TakeShot(); name != "" {
			if err := shot(name); err != nil {
				return err
			}
		}
		if done, err := l.W.ScriptState(); done {
			if err != nil {
				shot("FAILED")
				return err
			}
			break
		}
		if time.Now().After(deadline) {
			return errors.New("the demo script did not end in two minutes")
		}
		time.Sleep(2 * time.Millisecond)
	}
	settle := func(w *ui.Workspace) error {
		for end := time.Now().Add(20 * time.Second); ; {
			off.Frame(time.Now())
			if !w.Busy() {
				off.Frame(time.Now())
				return nil
			}
			if time.Now().After(end) {
				return errors.New("the workspace did not come to rest")
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	if err := settle(l.W); err != nil {
		return err
	}
	before := l.W.Summary()
	if n, last := l.W.Panics(); n > 0 {
		return fmt.Errorf("%d internal error(s) were caught: %s", n, last)
	}
	off.Release()
	if err := l.Close(); err != nil {
		return err
	}
	// restart
	l, err = openScratch(dir, false, o, nil)
	if err != nil {
		return fmt.Errorf("reopening: %w", err)
	}
	defer l.Close()
	off, err = newDemoSurface(l, shots, text, f.sys)
	if err != nil {
		return err
	}
	defer off.Release()
	if err := settle(l.W); err != nil {
		return err
	}
	if err := shot("after-restart"); err != nil {
		return err
	}
	if after := l.W.Summary(); after != before {
		return fmt.Errorf("after a restart the state is %+v, it was %+v", after, before)
	}
	fmt.Printf("demo: every step passed; after a restart: %+v\n", before)
	return nil
}

// demoSurface drives the demo: the GPU offscreen surface when pictures are
// asked for, the text surface beside it when text frames are, or the text
// surface alone.
type demoSurface struct {
	gio *giosurface.Offscreen
	txt *textsurface.Surface
	now time.Time // of the last frame
}

func newDemoSurface(l *ui.Loop, shots, text string, sys bool) (*demoSurface, error) {
	d := &demoSurface{}
	if shots != "" || text == "" {
		o, err := giosurface.NewOffscreen(l.W, giosurface.OffscreenOptions{Width: 1280, Height: 820, Scale: 2, SystemFonts: sys})
		if err != nil {
			return nil, err
		}
		d.gio = o
	}
	if text != "" {
		// 160 x 39 cells of 8 x 21 px: the window's 1280 x 820, rows as tall
		// as the editor's at 14 px
		d.txt = textsurface.New(l.W, textsurface.Options{Cols: 160, Rows: 39, CellW: 8, CellH: 21, Palette: textsurface.PaletteOf(ui.ColorNames(l.W.Theme()))})
	}
	return d, nil
}

// Frame builds a frame on the surface that drives the run.
func (d *demoSurface) Frame(now time.Time) {
	d.now = now
	if d.gio != nil {
		d.gio.Frame(now)
		return
	}
	d.txt.Frame(now)
}

// Text is the text frame of the last frame's state. Beside the GPU surface
// the text surface paints a frame of its own at the same instant (the
// client is told of the other scale, so shaped lines of the one backend
// never reach the other).
func (d *demoSurface) Text() string {
	if d.gio != nil {
		d.txt.Frame(d.now)
	}
	return d.txt.Dump()
}

func (d *demoSurface) Render() (*image.RGBA, time.Duration, error) { return d.gio.Render() }

func (d *demoSurface) Release() {
	if d.gio != nil {
		d.gio.Release()
	}
}
