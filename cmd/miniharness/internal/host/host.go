// Package host is the mini harness's terminal side, without Fyne: it types
// the batches the editor hands it into the terminal as one bracketed paste,
// and says when the person took the batch. It is a test rig
// (cmd/miniharness), not product.
//
// Taken is claimed only on evidence that the batch went with it: the
// person's enter on the line the batch was typed into (not after ctrl-C or
// ctrl-U cleared it; a line break inside a paste or an alt-enter is not an
// enter), or the person saying so (Confirm, the window's Taken button). A
// batch put on the clipboard is taken only by Confirm: where it was pasted
// is not this terminal's to see. Either way this is the person's word,
// never arrival: the route ends at "handed over" (R26).
//
// Submit presses enter itself only when the program in the terminal's
// foreground is a known agent, by executable name (DefaultAgents, or
// Terminal.Agents): never for a shell, ssh, tmux, docker or anything
// unknown, where enter would run the batch's lines as commands.
//
// A paste is typed only while the program reading the terminal has asked
// for bracketed paste (CSI ?2004h, seen in its output through Output): a
// real terminal sends the paste markers only then, and to any other
// program they are junk keys and every line break is an enter that runs a
// line. Otherwise the batch goes to the clipboard (Clipboard), or, with
// none, is typed as one line with no line break and no enter.
package host

import (
	"errors"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// DefaultAgents are the programs Submit presses enter for, by executable
// name: terminal agents that take a bracketed paste as one message.
var DefaultAgents = []string{"claude", "codex", "opencode", "aider", "gemini", "goose"}

// Bracketed paste: a terminal agent (or a shell's line editor) takes the
// text between these as one paste, newlines included, instead of running
// each line.
const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

// ErrNotRunning: the terminal has not started (or has ended); nothing was
// typed.
var ErrNotRunning = errors.New("the terminal is not running")

// Terminal is one terminal batches are typed into.
type Terminal struct {
	// Submit presses enter after a batch, but only when an agent is known
	// to be reading: bracketed paste is on (CSI ?2004h) and the program in
	// the foreground (SetForeground) is one of Agents by name. Mode 2004
	// alone says a line editor is reading, which may be a shell at its
	// prompt (a nested one, or over ssh), where enter would run the batch
	// as a command. Otherwise the text waits in the terminal's line for the
	// person, as without Submit.
	Submit bool
	// Agents are the executable names Submit presses enter for (nil:
	// DefaultAgents).
	Agents []string
	// Program names the program process pid runs (nil: ProgramName).
	Program func(pid int) string
	// Taken, if set, is called (on its own goroutine) when the person took
	// a batch that waited for them (see the package doc).
	Taken func()
	// Status, if set, is told what happened, for a line in the window.
	Status func(string)
	// Clipboard, if set, takes a batch the terminal cannot be given as a
	// paste (bracketed paste is off): the person pastes it where it
	// belongs. It is called with the Terminal's lock held: it must not
	// call back into the Terminal.
	Clipboard func(string)

	mu      sync.Mutex
	term    io.Writer // the terminal's input (its pty); nil until it runs
	fg      func() (pgrp int, shell, ok bool)
	waiting bool      // a batch was typed (or put on the clipboard) and not taken
	route   route     // where the waiting batch is
	cleared bool      // routeLine: the person cleared the line (ctrl-C, ctrl-U)
	keys    keyScan   // routeLine: where the person's input is (paste, escape)
	paste   bool      // the program asked for bracketed paste
	pasteBy int       // the foreground process group when it asked (0: unknown)
	esc     escScan   // where Output is inside an escape sequence
	handed  Handed    // how the last batch Type took was given
	lastOut time.Time // when Output last had bytes (zero: none yet)
}

// PromptQuiet is how long the shell in front must have been silent, after
// writing something, for AtPrompt to take it as sitting at its prompt.
const PromptQuiet = 250 * time.Millisecond

// Handed is how Type gave a batch to the terminal.
type Handed uint8

const (
	HandedNot       Handed = iota // not given (the terminal is not running, or Type failed)
	HandedPasted                  // pasted into the terminal's line; the person presses enter
	HandedSubmitted               // pasted, and enter pressed (Submit, an agent in front)
	HandedClipboard               // put on the clipboard; the person pastes it and presses Taken
	HandedOneLine                 // typed as one line without enter (no paste mode, no clipboard)
)

// LastHanded is how the last batch Type took was given.
func (t *Terminal) LastHanded() Handed {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.handed
}

// route is where a waiting batch is.
type route uint8

const (
	routeLine route = iota + 1 // typed into the terminal's line, not entered
	routeClip                  // on the clipboard: taken only by Confirm
)

// SetTerminal sets the terminal's input (nil: it ended).
func (t *Terminal) SetTerminal(w io.Writer) {
	t.mu.Lock()
	t.term = w
	t.paste, t.pasteBy, t.esc = false, 0, escScan{}
	t.mu.Unlock()
}

// SetForeground sets how to learn which program is in the terminal's
// foreground: its process group, and whether that is the shell itself (at
// its prompt); ok false when unknown. PtyForeground makes one from the
// pty. Without it, Submit never presses enter, and a bracketed-paste mode
// left on by a program that ended without turning it off cannot be told.
func (t *Terminal) SetForeground(fn func() (pgrp int, shell, ok bool)) {
	t.mu.Lock()
	t.fg = fn
	t.mu.Unlock()
}

// foreground is t.fg's answer (t.mu held).
func (t *Terminal) foreground() (pgrp int, shell, ok bool) {
	if t.fg == nil {
		return 0, false, false
	}
	return t.fg()
}

// agentInFront reports whether the program in the foreground is one of
// t's agents (t.mu held). The process group's leader is the program: a
// job's first process, the group a shell gives it.
func (t *Terminal) agentInFront() bool {
	pg, shell, ok := t.foreground()
	if !ok || shell || pg <= 0 {
		return false
	}
	agents, program := t.Agents, t.Program
	if agents == nil {
		agents = DefaultAgents
	}
	if program == nil {
		program = ProgramName
	}
	name := program(pg)
	return name != "" && slices.Contains(agents, name)
}

// pasteOn reports whether bracketed paste is on for the program in the
// foreground now (t.mu held): a mode turned on by a program no longer in
// the foreground (it ended without turning it off) is taken as off.
func (t *Terminal) pasteOn() bool {
	if !t.paste {
		return false
	}
	if pg, _, ok := t.foreground(); ok && t.pasteBy != 0 && pg != t.pasteBy {
		t.paste, t.pasteBy = false, 0
		return false
	}
	return true
}

func (t *Terminal) say(s string) {
	if t.Status != nil {
		t.Status(s)
	}
}

// Type gives text to the terminal. With bracketed paste on it is typed as
// one paste, then enter if Submit and an agent is in the foreground. With
// it off nothing is typed that could run: the text goes to Clipboard, or
// else is typed as one line (line breaks and tabs as spaces) without
// enter, Submit or not. ErrNotRunning means nothing was typed; any other
// error means it may have been typed in part. Waiting reports whether the
// person still has to take it.
func (t *Terminal) Type(text string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	// What Type did is not said here: the editor's delivery event follows,
	// and the window's one line about the batch is made from it and
	// LastHanded (cmd/miniharness status.go).
	t.handed = HandedNot
	if t.term == nil {
		return ErrNotRunning
	}
	paste := t.pasteOn()
	if !paste && t.Clipboard != nil {
		t.Clipboard(text)
		t.wait(routeClip)
		t.handed = HandedClipboard
		return nil
	}
	submit := paste && t.Submit && t.agentInFront()
	var out string
	if paste {
		out = pasteStart + Sanitize(text) + pasteEnd
		if submit {
			out += "\r"
		}
	} else {
		out = OneLine(text)
	}
	n, err := io.WriteString(t.term, out)
	switch {
	case err != nil && n == 0:
		return errors.Join(ErrNotRunning, err)
	case err != nil:
		return err
	}
	if submit {
		t.waiting, t.route = false, 0
	} else {
		t.wait(routeLine)
	}
	switch {
	case submit:
		t.handed = HandedSubmitted
	case paste:
		t.handed = HandedPasted
	default:
		t.handed = HandedOneLine
	}
	return nil
}

// Waiting reports whether the last batch still waits for the person
// (typed without enter, as one line, or put on the clipboard).
func (t *Terminal) Waiting() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.waiting
}

// WaitingOn is how the batch that still waits for the person was given:
// HandedClipboard (only Taken takes it), HandedPasted (in the terminal's
// line: Enter, or Taken), or HandedNot when none waits.
func (t *Terminal) WaitingOn() Handed {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case !t.waiting:
		return HandedNot
	case t.route == routeClip:
		return HandedClipboard
	}
	return HandedPasted
}

// PasteMode reports whether the program reading the terminal has bracketed
// paste on.
func (t *Terminal) PasteMode() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pasteOn()
}

// AtPrompt reports whether the program reading the terminal looks ready
// for a line: bracketed paste is on (zsh, bash 4.4+ with readline, fish
// turn it on at their prompt), or, for a shell that never does (/bin/sh:
// dash, bash 3.2; zsh without zle_bracketed_paste), the shell itself is in
// the foreground (when SetForeground says; a job of its own is not a
// prompt) and it has written something (its prompt) and then nothing for
// PromptQuiet. It is a heuristic for when to type a first command: typed
// early, the line still waits in the pty for the shell; the risk is only a
// startup file that reads the terminal taking it.
func (t *Terminal) AtPrompt() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pasteOn() {
		return true
	}
	if _, shell, ok := t.foreground(); ok && !shell {
		return false
	}
	return !t.lastOut.IsZero() && time.Since(t.lastOut) >= PromptQuiet
}

// Output is what the program writes to the terminal (the pty's output, on
// its way to the screen). Only the bracketed-paste mode, and when it last
// wrote (AtPrompt), are read from it.
func (t *Terminal) Output(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(p) > 0 {
		t.lastOut = time.Now()
	}
	for _, b := range p {
		if on, set := t.esc.feed(b); set {
			t.paste, t.pasteBy = on, 0
			if pg, _, ok := t.foreground(); on && ok {
				t.pasteBy = pg // the program that asked; another in its place has not
			}
		}
	}
}

// wait marks a batch waiting on r (t.mu held).
func (t *Terminal) wait(r route) {
	t.waiting, t.route, t.cleared, t.keys = true, r, false, keyScan{}
}

// Confirm is the person saying the waiting batch was taken (a button in
// the window): for a batch on the clipboard, or a line they cleared and
// gave another way.
func (t *Terminal) Confirm() {
	t.mu.Lock()
	taken := t.waiting
	t.waiting, t.route = false, 0
	t.mu.Unlock()
	if taken {
		t.say("Marked as taken. The next comments can be sent now.")
		if t.Taken != nil {
			go t.Taken()
		}
	}
}

// UserInput is what the person types (the terminal widget's writes): it
// goes to the terminal. While a batch waits in the line it was typed into,
// the person's enter takes it (not after the line was cleared).
func (t *Terminal) UserInput(p []byte) (int, error) {
	t.mu.Lock()
	term := t.term
	taken := t.waiting && t.takes(p)
	if taken {
		t.waiting, t.route = false, 0
	}
	t.mu.Unlock()
	if term == nil {
		return 0, io.ErrClosedPipe
	}
	n, err := term.Write(p)
	if taken {
		t.say("You pressed Enter in the terminal. The next comments can be sent now.")
		if t.Taken != nil {
			go t.Taken() // not on the window's goroutine
		}
	}
	return n, err
}

// takes follows the person's input while a batch waits and reports whether
// it took the batch (t.mu held). Only a batch typed into the line is taken
// by an enter; one on the clipboard waits for Confirm.
func (t *Terminal) takes(p []byte) bool {
	if t.route != routeLine {
		return false
	}
	for _, b := range p {
		switch t.keys.feed(b) {
		case keyClear: // the line, batch and all, is gone
			t.cleared = true
			t.say("The pasted comments were cleared from the terminal's line. Send them another way and press Taken; new comments wait until then.")
		case keyEnter:
			if !t.cleared {
				return true
			}
		}
	}
	return false
}

// keyScan follows the person's input far enough to tell an enter from a
// CR that is not one: a line break inside a bracketed paste (ESC [200~ to
// ESC [201~), or alt-enter (ESC CR, a newline in an agent's input box).
type keyScan struct {
	state   uint8 // 0 keys, 1 after ESC, 2 in CSI
	params  []byte
	inPaste bool
}

type key uint8

const (
	keyOther key = iota
	keyEnter     // CR, typed
	keyClear     // ctrl-C or ctrl-U, typed
)

func (s *keyScan) feed(b byte) key {
	switch s.state {
	case 1: // after ESC: CSI, or ESC + key (alt-key, alt-enter included)
		s.state = 0
		if b == '[' {
			s.state, s.params = 2, s.params[:0]
		}
		return keyOther
	case 2:
		switch {
		case b >= 0x30 && b <= 0x3f && len(s.params) < 16:
			s.params = append(s.params, b)
		case b >= 0x40 && b <= 0x7e: // final byte
			s.state = 0
			if b == '~' {
				switch string(s.params) {
				case "200":
					s.inPaste = true
				case "201":
					s.inPaste = false
				}
			}
		}
		return keyOther
	}
	switch {
	case b == 0x1b:
		s.state = 1
	case s.inPaste:
	case b == '\r':
		return keyEnter
	case b == 0x03 || b == 0x15:
		return keyClear
	}
	return keyOther
}

// programName is the name of the program a command line runs: its first
// word's base name, or, for an interpreter (node, bun, deno, python), its
// script's. A path with spaces is not handled (a test rig's limit).
func programName(args string) string {
	f := strings.Fields(args)
	if len(f) == 0 {
		return ""
	}
	name := path.Base(f[0])
	if name == "node" || name == "bun" || name == "deno" || strings.HasPrefix(name, "python") {
		for _, a := range f[1:] {
			if !strings.HasPrefix(a, "-") {
				return path.Base(a)
			}
		}
	}
	return name
}

// Sanitize makes text safe to type inside a bracketed paste: no escape or
// other control character (one could end the paste and run the rest as
// keys), newlines as carriage returns (what a terminal sends for a pasted
// line break), tabs kept.
func Sanitize(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch {
		case r == '\n':
			b.WriteByte('\r')
		case r == '\t':
			b.WriteByte('\t')
		case r == '\r':
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			// dropped: C0, DEL and C1 controls
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// OneLine makes text safe to type outside a bracketed paste: Sanitize's
// rules, and line breaks and tabs (enter, completion) as spaces.
func OneLine(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, Sanitize(text))
}

// escScan follows the program's output far enough to see the
// bracketed-paste mode set and reset: CSI ? Pm h / CSI ? Pm l with 2004
// among the parameters, and a full reset (ESC c).
type escScan struct {
	state  uint8 // 0 text, 1 after ESC, 2 in CSI
	params []byte
}

// feed takes one byte; set reports that it ended a sequence that sets the
// mode, to on.
func (s *escScan) feed(b byte) (on, set bool) {
	switch s.state {
	case 0:
		switch b {
		case 0x1b:
			s.state = 1
		case 0x9b: // 8-bit CSI
			s.state, s.params = 2, s.params[:0]
		}
	case 1:
		switch b {
		case '[':
			s.state, s.params = 2, s.params[:0]
		case 'c':
			s.state = 0
			return false, true
		case 0x1b:
		default:
			s.state = 0
		}
	case 2:
		switch {
		case b >= 0x30 && b <= 0x3f: // parameter bytes: digits ; ? ...
			if len(s.params) < 64 {
				s.params = append(s.params, b)
			}
		case b >= 0x20 && b <= 0x2f: // intermediate bytes
			s.params = append(s.params[:0], 'x') // not a private mode set
		case b >= 0x40 && b <= 0x7e: // final byte
			s.state = 0
			p := string(s.params)
			if (b == 'h' || b == 'l') && strings.HasPrefix(p, "?") {
				for _, f := range strings.Split(p[1:], ";") {
					if f == "2004" {
						return b == 'h', true
					}
				}
			}
		case b == 0x1b:
			s.state = 1
		case b == 0x18 || b == 0x1a: // CAN, SUB cancel
			s.state = 0
		}
	}
	return false, false
}
