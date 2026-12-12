package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/host"
	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/review/gitguard"
)

// The milestone, end to end in one process: open a file of a git
// repository in the editor, type an edit, save it, comment on a range,
// send, and see the batch reach the terminal's input (or the clipboard
// fallback) exactly once. Keys are synthesized through the window's event
// queue, so they pass the editor's key hook and its input method as real
// ones do. Two steps use the API: Open (the host's call: there is no key
// for "open this file" in a side pane) and, only if the keys do not give
// the range, the selection (Reveal); the check says which was used.

const (
	milestoneFile = "notes.txt"
	milestoneText = "line one\nline two\nline three\nline four\n"
	edit          = "zq "         // typed at the start of line 1
	marker        = "mhmilestone" // the comment's body: counted in the terminal's input
)

// clearInheritedGitEnv clears inherited GIT_* variables except the config and
// exec-path set kept by review/gitguard.Env(), so -selftest and any child
// processes it spawns cannot be steered by GIT_DIR/GIT_WORK_TREE/etc.
func clearInheritedGitEnv() {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(k, "GIT_") {
			continue
		}
		switch k {
		case "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_EXEC_PATH":
		default:
			_ = os.Unsetenv(k)
		}
	}
}

// milestoneRepo makes a git repository with one committed file.
func milestoneRepo() (string, error) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "miniharness-selftest-")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, milestoneFile), []byte(milestoneText), 0o644); err != nil {
		return "", err
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", milestoneFile},
		{"-c", "user.name=selftest", "-c", "user.email=selftest@invalid", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "start"},
	} {
		cmd := gitguard.Command(context.Background(), gitPath, append([]string{"-c", "gc.auto=0", "-c", "maintenance.auto=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			os.RemoveAll(dir)
			return "", fmt.Errorf("git %s: %v: %s", args[0], err, out)
		}
	}
	return dir, nil
}

// recorder sees what the batch route gives the terminal and the clipboard,
// and the batches Deliver was handed.
type recorder struct {
	mu      sync.Mutex
	typed   bytes.Buffer
	clip    []string
	batches []embed.Batch
}

type teeWriter struct {
	w io.Writer
	r *recorder
}

func (t teeWriter) Write(p []byte) (int, error) {
	t.r.mu.Lock()
	t.r.typed.Write(p)
	t.r.mu.Unlock()
	return t.w.Write(p)
}

func (r *recorder) tee(w io.Writer) io.Writer { return teeWriter{w, r} }

func (r *recorder) clipboard(s string) {
	r.mu.Lock()
	r.clip = append(r.clip, s)
	r.mu.Unlock()
}

func (r *recorder) batch(b embed.Batch) {
	r.mu.Lock()
	r.batches = append(r.batches, b)
	r.mu.Unlock()
}

// seen is everything given to the terminal and the clipboard, and the
// batches.
func (r *recorder) seen() (typed string, clip []string, batches []embed.Batch) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.typed.String(), append([]string(nil), r.clip...), append([]embed.Batch(nil), r.batches...)
}

// Keys: macOS virtual key codes and the characters AppKit gives them.
var keyCodes = map[rune]uint16{
	'a': 0, 's': 1, 'd': 2, 'f': 3, 'h': 4, 'g': 5, 'z': 6, 'x': 7, 'c': 8, 'v': 9, 'b': 11, 'q': 12,
	'w': 13, 'e': 14, 'r': 15, 'y': 16, 't': 17, 'o': 31, 'u': 32, 'i': 34, 'p': 35, 'l': 37,
	'j': 38, 'k': 40, 'n': 45, 'm': 46, ' ': 49,
}

const (
	codeReturn = 36
	codeLeft   = 123
	codeRight  = 124
	codeDown   = 125
	// AppKit sets these for arrow keys.
	arrowMods = 1<<23 | 1<<21 // NSEventModifierFlagFunction | NumericPad
)

func (s *selfTest) key(chars string, code uint16, mods uint64) {
	main0(func() { synth.Key(s.ns, chars, code, mods) })
}

func (s *selfTest) typeKeys(text string) {
	for _, r := range text {
		c, ok := keyCodes[r]
		if !ok {
			panic(fmt.Sprintf("selftest: no key for %q", r))
		}
		s.key(string(r), c, 0)
	}
}

func (s *selfTest) state(d time.Duration, cond func(embed.State) bool) (embed.State, bool) {
	var st embed.State
	ok := waitFor(d, func() bool { st = s.pane.Editor().State(); return cond(st) })
	return st, ok
}

func (s *selfTest) milestone() {
	ed := s.pane.Editor()
	disk := func() string { b, _ := os.ReadFile(filepath.Join(s.root, milestoneFile)); return string(b) }

	// 1. Open (API: the host's call).
	if err := ed.Open(s.file, embed.Lines{}); err != nil {
		s.check("M1 open (API)", false, "%v", err)
		return
	}
	st, ok := s.state(5*time.Second, func(st embed.State) bool { return st.Path == milestoneFile })
	s.check("M1 open (API)", ok, "path %q pane %q", st.Path, st.Pane)
	if !ok {
		return
	}
	st, ok = s.state(3*time.Second, func(st embed.State) bool { return st.Focused })
	s.check("M1 editor has the keyboard", ok, "focused %v; %s", st.Focused, s.keyInfo())

	// 2. Type an edit at the start of the file (keys).
	s.typeKeys(edit)
	st, ok = s.state(3*time.Second, func(st embed.State) bool { return st.Dirty })
	s.check("M2 type edit (keys)", ok, "dirty %v, disk unchanged %v", st.Dirty, disk() == milestoneText)

	// 3. Save (cmd-S) and read the file on disk.
	s.key("s", keyCodes['s'], synth.Command)
	st, ok = s.state(3*time.Second, func(st embed.State) bool { return !st.Dirty })
	got := disk()
	s.check("M3 save cmd-S (keys)", ok && got == edit+milestoneText, "dirty %v, disk %q", st.Dirty, got)

	// 4. Select lines 2-3 (keys): down, line start, shift-down, shift-cmd-right.
	s.key("", codeDown, arrowMods)
	s.key("", codeLeft, arrowMods|synth.Command)
	s.key("", codeDown, arrowMods|synth.Shift)
	s.key("", codeRight, arrowMods|synth.Shift|synth.Command)
	want := embed.Lines{From: 2, To: 3}
	st, ok = s.state(2*time.Second, func(st embed.State) bool { return st.Selection == want })
	how := "keys"
	if !ok {
		how = "API Reveal, the keys gave " + fmt.Sprint(st.Selection)
		_ = ed.Reveal(milestoneFile, want)
		st, ok = s.state(2*time.Second, func(st embed.State) bool { return st.Selection == want })
	}
	s.check("M4 select lines 2-3", ok, "selection %v (%s)", st.Selection, how)

	// 5. Comment on it: the editor's comment key (ctrl-alt-C: cmd-K is the
	// host's, reservedKeys), type, and (once the terminal is up) cmd-enter
	// adds it and sends.
	s.key("c", keyCodes['c'], synth.Control|synth.Option)
	st, ok = s.state(2*time.Second, func(st embed.State) bool { return st.Pane == "comment" && st.CaretIn == "comment" })
	s.check("M5 comment box ctrl-alt-C (keys)", ok, "pane %q caret in %q; comment.add on %v", st.Pane, st.CaretIn, commandKeys(ed, embed.CmdComment))
	s.typeKeys(marker)
	select {
	case <-s.started:
	case <-time.After(5 * time.Second):
	}
	// The shell turns bracketed paste on at its prompt; without it the
	// batch goes to the clipboard (both are the route working).
	waitFor(8*time.Second, s.tty.PasteMode)
	s.key("\r", codeReturn, synth.Command)

	// 6. Sent once, with the file and the range.
	var bs []embed.Batch
	ok = waitFor(5*time.Second, func() bool { _, _, bs = s.rec.seen(); return len(bs) > 0 })
	time.Sleep(1500 * time.Millisecond) // a second delivery would come by now
	typed, clip, bs := s.rec.seen()
	if !ok || len(bs) != 1 {
		s.check("M6 send cmd-enter (keys)", false, "Deliver called %d times; state %+v", len(bs), ed.State())
		return
	}
	b := bs[0]
	it := embed.Item{}
	if len(b.Items) == 1 {
		it = b.Items[0]
	}
	ok = len(b.Items) == 1 && it.Path == milestoneFile && it.Lines == want && strings.Contains(it.Body, marker) &&
		strings.Contains(b.Text, milestoneFile) && strings.Contains(b.Text, marker)
	s.check("M6 send cmd-enter (keys)", ok, "1 batch, items %d: %s %v %q", len(b.Items), it.Path, it.Lines, it.Body)

	// 7. In the terminal's input as one bracketed paste (the text as
	// host.Sanitize leaves it), or on the clipboard as it is, exactly once.
	pasted := "\x1b[200~" + host.Sanitize(b.Text) + "\x1b[201~"
	route, nText := "terminal (bracketed paste)", strings.Count(typed, pasted)
	if len(clip) > 0 {
		route = "clipboard fallback (bracketed paste was off)"
		for _, c := range clip {
			if c == b.Text {
				nText++
			}
		}
	}
	n := strings.Count(typed+strings.Join(clip, "\x00"), marker)
	s.check("M7 batch arrives once", n == 1 && nText == 1 && strings.Contains(typed+strings.Join(clip, ""), milestoneFile),
		"route %s; the comment %d time(s), the whole batch %d time(s); delivery %s", route, n, nText, ed.State().Last.Delivery)

	s.commentByClick()
}

// commentByClick (M8): the gutter's comment button clicked with the real
// pointer opens the comment box with the caret and the keys in it (not
// left blinking in the code); typed keys land in the box, not the file;
// enter adds the draft and gives the caret back to the file.
func (s *selfTest) commentByClick() {
	ed := s.pane.Editor()
	main0(func() { s.win.Canvas().Focus(s.pane) })
	_ = ed.Reveal(milestoneFile, embed.Lines{From: 2, To: 3}) // a selection: its button shows without hover
	st, ok := s.state(3*time.Second, func(st embed.State) bool { return st.CommentButton.Line == 3 })
	s.check("M8 comment button shown", ok, "button %+v selection %v", st.CommentButton, st.Selection)
	if !ok {
		return
	}
	drafts := st.Drafts
	main0(func() {
		k := synth.ContentWidth(s.ns) / float64(s.win.Canvas().Size().Width)
		pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(s.pane)
		synth.Click(s.ns, (float64(pos.X)+float64(st.CommentButton.X))*k, (float64(pos.Y)+float64(st.CommentButton.Y))*k)
	})
	st, ok = s.state(3*time.Second, func(st embed.State) bool { return st.Pane == "comment" && st.CaretIn == "comment" })
	s.check("M8 comment box by click: caret in the box", ok, "pane %q caret in %q", st.Pane, st.CaretIn)
	if !ok {
		return
	}
	s.typeKeys("by click")
	st, ok = s.state(2*time.Second, func(st embed.State) bool { return st.Dirty })
	s.check("M8 typed keys land in the box", !ok, "file dirty %v (true: the keys went to the code)", st.Dirty)
	s.key("\r", codeReturn, 0)
	st, ok = s.state(3*time.Second, func(st embed.State) bool { return st.Drafts == drafts+1 && st.CaretIn == "file" })
	s.check("M8 enter adds the draft, caret back in the file", ok, "drafts %d (was %d) caret in %q pane %q", st.Drafts, drafts, st.CaretIn, st.Pane)
}

// keyInfo says why keys do or do not reach the editor.
func (s *selfTest) keyInfo() string {
	var key bool
	var resp string
	main0(func() { key, resp = synth.KeyInfo(s.ns) })
	return fmt.Sprintf("window key %v, first responder %s", key, resp)
}
