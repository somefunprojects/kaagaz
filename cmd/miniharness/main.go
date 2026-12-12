// Command miniharness is the reference for embedding the kaagaz editor in
// a Fyne harness, and a test rig: one window, a terminal running your shell
// (as a login shell, the way a terminal app starts it: host.ShellFor) on the left, the editor on the right (embed/fyne). Comment on lines in
// the editor (ctrl-alt-C, type, cmd-enter sends) and the batch is typed into the
// terminal as one bracketed paste, if the program there turned bracketed
// paste on; if not, it goes to the clipboard (typed, its lines would run).
// Enter is pressed only with -submit, and then only when the program in
// the terminal's foreground is a known agent by executable name (claude,
// codex, opencode, aider, gemini, goose; -agents a,b,c replaces the list):
// a shell at its prompt turns bracketed paste on too (nested, over ssh, in
// tmux or docker), and enter there would run the batch as commands.
// Otherwise the text waits in the terminal's line (or on the clipboard),
// and the editor holds the next batch until you take it: enter on that
// line, or, for the clipboard, press "Taken" in the window once you have
// pasted it. Another command typed meanwhile ("ls") does not count.
//
//	cd cmd/miniharness && go build -o /tmp/mh . && /tmp/mh [-submit] [-agents LIST] [-run CMD] [FILE|DIR]
//
// FILE is opened; DIR (default: the current directory) is the workspace,
// and its README or first file is opened. -run CMD types CMD into the shell
// at its first prompt (an agent such as `claude`). -selftest drives the
// milestone (open, edit, save, comment, send into the terminal) and the
// embedding checks from inside the process, in a temporary git repository
// of its own, and exits non-zero on a failure (needs an unlocked
// display; see selftest.go).
//
// Host shortcuts while the editor has the keyboard: the set a real harness
// keeps (Cmd-K its palette, Cmd-1..9 and Cmd-Option-1..9 quick switching;
// Ctrl for Cmd on Linux). Here Cmd-1 focuses the terminal, Cmd-2 the
// editor, Cmd-K and the others only say in the status line that the host
// got them. The editor's own keys avoid all of them (embed.Keymap); the
// "Editor keys" check turns capture on (embed.Editor.SetCapture): the
// editor then has every key, Cmd-K and Cmd-1 included. The "Comment"
// button runs the editor's command with no key (embed.Editor.Run).
//
// Linux: the editor's view is an X11 child window of Fyne's. The harness
// runs Fyne on X11 (it sets FYNE_PLATFORM=x11; on a Wayland session that is
// XWayland), and must be built with -tags nowayland so that Gio does too:
//
//	cd cmd/miniharness && go build -tags nowayland -o /tmp/mh . && /tmp/mh -selftest
//
// This is its own Go module: the kaagaz module does not import Fyne.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
	terminal "github.com/fyne-io/terminal"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/embed"
	fyneembed "github.com/somefunprojects/kaagaz/embed/fyne"
	"github.com/somefunprojects/kaagaz/review/gitguard"
)

func main() {
	submit := flag.Bool("submit", false, "press enter after typing a batch when a known agent (-agents) is the terminal's foreground program")
	agents := flag.String("agents", strings.Join(host.DefaultAgents, ","), "the `names` of the agent executables -submit presses enter for, comma-separated")
	run := flag.String("run", "", "a `command` to type into the shell once it starts, e.g. claude")
	keys := flag.String("keys", "vscode", "the editor's key `preset`: vscode or jetbrains")
	look := flag.String("look", "", "the editor's `look`: ayu-dark, or none for its own")
	font := flag.String("font", "", "the code font's `family`, an installed font (e.g. \"MesloLGLDZ Nerd Font\"); none: Go Mono")
	selftest := flag.Bool("selftest", false, "run the embedding checks in-process, print PASS/FAIL, exit")
	flag.Parse()
	if flag.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "usage: miniharness [-keys PRESET] [-submit] [-agents LIST] [-run CMD] [-selftest] [FILE|DIR]")
		os.Exit(2)
	}
	arg := flag.Arg(0)
	var st *selfTest
	if *selftest {
		if arg != "" {
			fmt.Fprintln(os.Stderr, "miniharness: -selftest makes its own repository: give no FILE|DIR")
			os.Exit(2)
		}
		clearInheritedGitEnv()
		dir, err := milestoneRepo()
		if err != nil {
			fmt.Fprintln(os.Stderr, "miniharness: self-test repository:", err)
			os.Exit(2)
		}
		defer os.RemoveAll(dir)
		st = &selfTest{rec: &recorder{}, tmp: dir}
		arg = dir
	}
	var keymap embed.Keymap
	switch *keys {
	case "vscode":
	case "jetbrains":
		keymap.Preset = embed.PresetJetBrains
	default:
		fmt.Fprintln(os.Stderr, "miniharness: -keys is vscode or jetbrains")
		os.Exit(2)
	}
	theme, ok := looks[*look]
	if !ok {
		fmt.Fprintln(os.Stderr, "miniharness: -look is ayu-dark or left out")
		os.Exit(2)
	}
	if *font != "" && theme != nil {
		t := *theme // the look names the code face: the flag's wins
		t.Code.Family = *font
		theme = &t
	}
	root, file, err := workspace(arg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "miniharness:", err)
		os.Exit(2)
	}

	forceX11() // Linux: the editor's view is an X11 window (platform_linux.go)
	a := app.NewWithID("dev.kaagaz.miniharness")
	w := a.NewWindow("miniharness: " + root)
	status := widget.NewLabel("starting…")
	say := func(s string) { fyne.Do(func() { status.SetText(s) }) }

	// The terminal, and the route batches take into it.
	term := terminal.New()
	term.SetStartDir(root)
	// The person's login shell, as a terminal app starts it (shell_unix.go);
	// made before the widget is laid out, whose first size it waits for.
	// dt in the terminal reaches the editor on this socket (control.go).
	ln, ctl, lerr := listenControl()
	shell := shellRunner(term, root, ctl)
	tty := &host.Terminal{Submit: *submit, Agents: strings.Split(*agents, ","), Status: say, Clipboard: func(s string) {
		if st != nil {
			st.rec.clipboard(s) // the self-test leaves your clipboard alone
			return
		}
		fyne.Do(func() { w.Clipboard().SetContent(s) })
	}}
	started := make(chan struct{})
	term.SetReadWriter(terminal.ReadWriterConfiguratorFunc(func(r io.Reader, pty io.WriteCloser) (io.Reader, io.WriteCloser) {
		var in io.Writer = pty
		if st != nil {
			in = st.rec.tee(pty) // what the batch route types, for the self-test
		}
		tty.SetTerminal(in)
		if f, ok := pty.(*os.File); ok {
			tty.SetForeground(host.PtyForeground(f)) // -submit enters only into an agent
		}
		close(started)
		return programOutput{r, tty}, userInput{tty, pty}
	}))

	// Shortcuts the host keeps while the editor has the keyboard
	// (shortcuts.go): Cmd-1 and Cmd-2 switch panes; Cmd-K and the rest of
	// the reserved set are the host's too.
	toTerm, toEditor, palette, others := reservedShortcuts()
	keep := append([]fyne.KeyboardShortcut{toTerm, toEditor, palette}, others...)

	// How the terminal was given each batch, for the status line.
	var handedMu sync.Mutex
	handed := map[int]host.Handed{}

	// The editor.
	var ed *embed.Editor
	var closed func(embed.CloseOutcome) // set below, once the editor is made
	pane, err := fyneembed.New(w, embed.Options{
		OnCloseOutcome: func(o embed.CloseOutcome) { closed(o) },
		Root:           root,
		Keymap:         keymap,
		Look:           theme,
		Font:           embed.Font{Family: *font},
		SystemFonts:    *font != "",
		SessionTitle:   "the terminal",
		Deliver: func(ctx context.Context, b embed.Batch) (embed.Reach, error) {
			if st != nil {
				st.rec.batch(b)
			}
			err := tty.Type(b.Text)
			handedMu.Lock()
			handed[b.Seq] = tty.LastHanded()
			handedMu.Unlock()
			switch {
			case errors.Is(err, host.ErrNotRunning):
				return 0, embed.ErrNotSent // held; goes again after Ready
			case err != nil:
				return 0, err // typed in part, or not: UNCERTAIN
			}
			if tty.Waiting() {
				// In the terminal's line or on the clipboard: the next
				// batch waits for the person's enter (tty.Taken).
				return embed.HandedOverWait, nil
			}
			return embed.HandedOver, nil // typed and submitted
		},
		OnEvent: func(ev embed.Event) {
			switch ev.Kind {
			case embed.EvOpenFailed:
				say(fmt.Sprintf("could not open %s: %v", ev.Path, ev.Err))
			case embed.EvDelivery:
				l := ev.State.Last
				handedMu.Lock()
				how := handed[l.Seq]
				handedMu.Unlock()
				if heldAlone(l, how, tty.Waiting()) {
					say(commentCount(l.Comments) + " waiting to be sent.")
				} else {
					if how == host.HandedNot && (l.Delivery == comments.Held || l.Delivery == comments.Sealed) {
						how = tty.WaitingOn() // held behind the earlier batch: where that one is
					}
					say(batchLine(l, how))
				}
			}
		},
	}, fyneembed.Options{Shortcuts: keep})
	if err != nil {
		fmt.Fprintln(os.Stderr, "miniharness:", err)
		os.Exit(1)
	}
	ed = pane.Editor()
	tty.Taken = ed.Ready
	if lerr == nil {
		lerr = ed.Serve(context.Background(), ln, embed.ServeOptions{Workspace: ctl.Workspace, Peer: "miniharness"})
	}
	if lerr != nil {
		fmt.Fprintln(os.Stderr, "miniharness: kgz will not reach the editor:", lerr)
	}
	// On the terminal too: it takes every shortcut typed in it (shortcuts.go).
	addHostShortcut(toTerm, func() { w.Canvas().Focus(term) }, w.Canvas(), term)
	addHostShortcut(toEditor, func() { w.Canvas().Focus(pane) }, w.Canvas(), term)
	// The rest on the canvas only: in the terminal Ctrl-K (Linux) is the
	// shell's.
	addHostShortcut(palette, func() {
		if st != nil {
			st.palette.Add(1)
		}
		say("Cmd-K: the host's palette (a real harness opens it here)")
	}, w.Canvas())
	for _, sc := range others {
		addHostShortcut(sc, func() { say(sc.ShortcutName() + ": the host's quick switch") }, w.Canvas())
	}

	split := container.NewHSplit(term, pane)
	// The person's word that a batch on the clipboard was taken (the only
	// way it is: where it was pasted is not the terminal's to see), or a
	// line they cleared was given another way: the next batch may follow.
	taken := widget.NewButton("Taken", tty.Confirm)
	// The editor's command from the host's own button: no key needed.
	commentBtn := widget.NewButton("Comment", func() {
		_ = ed.Run(embed.CmdComment)
		w.Canvas().Focus(pane)
	})
	// Capture: every key to the editor (its standalone keymap) until off.
	capture := widget.NewCheck("Editor keys", func(on bool) {
		ed.SetCapture(on)
		w.Canvas().Focus(pane)
	})
	tools := container.NewHBox(capture, commentBtn, taken)
	w.SetContent(container.NewBorder(container.NewBorder(nil, nil, nil, tools, status), nil, nil, nil, split))
	w.Resize(fyne.NewSize(1400, 800))

	// The close duty (R95): the editor never saves on its own. The window's
	// close asks the editor to close (RequestClose): with every file clean
	// it closes at once; otherwise its own modal asks the person (Save all,
	// Discard all, Cancel), and OnCloseOutcome (below) says how it ended.
	quit := func() { ed.RequestClose() }
	closed = func(o embed.CloseOutcome) {
		switch o.Kind {
		case embed.Closed, embed.ClosedSaved, embed.ClosedDiscarded:
			go func() { // Done needs the main loop: never wait on it there
				select {
				case <-ed.Done():
					if err := ed.Err(); err != nil {
						fmt.Fprintln(os.Stderr, "miniharness:", err)
					}
				case <-time.After(3 * time.Second):
					fmt.Fprintln(os.Stderr, "miniharness: the editor did not finish closing")
				}
				fyne.Do(a.Quit)
			}()
		case embed.CloseSaveFailed:
			for _, r := range o.Left {
				fyne.Do(func() { say(r.Path + " not saved: " + r.Outcome.String() + " " + r.Why) })
			}
		case embed.CloseRefused:
			fyne.Do(func() { say("not closed: " + o.Why) })
		}
	}
	w.SetCloseIntercept(quit)

	go func() {
		if err := shell(); err != nil {
			say("terminal: " + err.Error())
		}
		tty.SetTerminal(nil)
	}()
	if *run != "" {
		go func() {
			<-started
			// Typed at the shell's first prompt, after its startup files
			// (AtPrompt: bracketed paste on, as zsh, bash and fish turn
			// it on there, or the shell in front and quiet, for /bin/sh
			// and others that never do): one that reads
			// the terminal (a prompt in an rc file) would take it before.
			// Typed earlier it would still wait in the pty for the shell.
			waitFor(10*time.Second, tty.AtPrompt)
			tty.UserInput([]byte(*run + "\r"))
		}()
	}
	if st != nil {
		st.file, st.started, st.tty, st.root, st.quit, st.ctl = file, started, tty, root, quit, ctl
		st.app, st.win, st.split, st.term, st.pane, st.capture = a, w, split, term, pane, capture
	} else if file != "" {
		if err := ed.Open(file, embed.Lines{}); err != nil {
			say(err.Error())
		}
	} else {
		say("no file to open in " + root)
	}

	a.Lifecycle().SetOnStarted(func() {
		w.Canvas().Focus(pane) // the editor starts with the keyboard
		if st != nil {
			go st.run()
			go st.watchdog(4 * time.Minute)
		}
	})
	w.ShowAndRun()
	if st != nil && st.failures > 0 {
		if st.tmp != "" {
			os.RemoveAll(st.tmp) // os.Exit skips the deferred removal
		}
		os.Exit(1)
	}
}

// programOutput is what the program in the terminal writes, on its way to
// the screen: the host reads the bracketed-paste mode from it.
type programOutput struct {
	r io.Reader
	t *host.Terminal
}

func (p programOutput) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.t.Output(b[:n])
	return n, err
}

// userInput is the terminal widget's writer: what the person types goes
// through the host (so an enter after a batch counts as taken).
type userInput struct {
	t *host.Terminal
	c io.Closer
}

func (u userInput) Write(p []byte) (int, error) { return u.t.UserInput(p) }
func (u userInput) Close() error                { return u.c.Close() }

// workspace turns FILE|DIR into the editor's root (the git work tree around
// it, which the review needs, else the directory) and the file to open.
func workspace(arg string) (root, file string, err error) {
	if arg == "" {
		arg = "."
	}
	abs, err := filepath.Abs(arg)
	if err == nil {
		// Spelled as the disk spells it (/var is /private/var), as the
		// editor's root and git's top level are.
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		return "", "", err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", "", err
	}
	dir := abs
	if !fi.IsDir() {
		dir, file = filepath.Dir(abs), abs
	}
	root = dir
	if gitPath, err := exec.LookPath("git"); err == nil {
		cmd := gitguard.Command(context.Background(), gitPath, "rev-parse", "--show-toplevel")
		cmd.Dir = dir
		if out, err := cmd.Output(); err == nil {
			root = strings.TrimSpace(string(out))
		}
	}
	if file == "" {
		file = firstFile(dir)
	}
	return root, file, nil
}

// firstFile is dir's README, else its first regular file, else "".
func firstFile(dir string) string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	first := ""
	for _, e := range ents {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if strings.HasPrefix(strings.ToUpper(e.Name()), "README") {
			return filepath.Join(dir, e.Name())
		}
		if first == "" {
			first = filepath.Join(dir, e.Name())
		}
	}
	return first
}
