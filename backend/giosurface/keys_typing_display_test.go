//go:build darwin && !ios && giosurface_display

package giosurface

// The typing row: 200 plain letters typed through the window server's HID
// tap into the whole editor (ui.Loop), into the file, the comment box and
// the find field, counting what the client is told (frames, Strokes,
// KeyReleases, the focused box's text) and Gio's frames (the surface's own
// trace, DT_IME_TRACE: "frame" a Gio frame that reached input, "gio key" a
// key event drain took). It needs nothing of the key-up branch, so the same
// file gives the numbers on editor (with keys_monitor_displayhelp_darwin.go
// and keys_told_displayhelp_darwin.go beside it):
//
//	KM_HOST=standalone go test -tags giosurface_display -run TestDisplayTypingRow -v ./backend/giosurface
//	KM_HOST=embedded (same)

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

type tyClient struct {
	w  *ui.Workspace
	mu sync.Mutex

	frames, strokes, releases int
	text, focus               string
}

func (c *tyClient) Event(h port.Host, e port.Event) {
	c.mu.Lock()
	switch e := e.(type) {
	case port.Stroke:
		if e.Key != port.KeyNone {
			c.strokes++
		}
	case port.KeyRelease:
		c.releases++
	}
	c.mu.Unlock()
	c.w.Event(h, e)
}

func (c *tyClient) Frame(h port.Host, f port.FrameInfo, cv port.Canvas, s port.Shaper) {
	c.w.Frame(h, f, cv, s)
	ti := c.w.TextInput()
	text, focus := ti.TextForRange(0, ti.Len()), c.w.Focus()
	c.mu.Lock()
	c.frames++
	c.text, c.focus = text, focus
	c.mu.Unlock()
}

func (c *tyClient) TextInput() port.TextInputClient { return c.w.TextInput() }
func (c *tyClient) SetWake(f func())                { c.w.SetWake(f) }

func (c *tyClient) snap() (frames, strokes, releases int, text, focus string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.frames, c.strokes, c.releases, c.text, c.focus
}

// tyLetters: US key codes of a to z.
var tyLetters = map[byte]uint16{'a': 0, 'b': 11, 'c': 8, 'd': 2, 'e': 14, 'f': 3, 'g': 5, 'h': 4, 'i': 34, 'j': 38, 'k': 40, 'l': 37, 'm': 46,
	'n': 45, 'o': 31, 'p': 35, 'q': 12, 'r': 15, 's': 1, 't': 17, 'u': 32, 'v': 9, 'w': 13, 'x': 7, 'y': 16, 'z': 6}

func TestDisplayTypingRow(t *testing.T) {
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): the typing row was NOT run")
	}
	const sec = time.Second
	var cg bool
	onMainWait(func() { cg = kmCanPost() })
	if !cg {
		t.Fatal("this process may not post to the window server: the typing row needs it")
	}
	var was string
	var sel int
	onMainWait(func() { was = tkSource(); sel = tkSelect("com.apple.keylayout.US", false) })
	defer func() {
		onMainWait(func() { tkSelect(was, false) })
		if sel == 2 {
			onMainWait(func() { tkSelect("com.apple.keylayout.US", true) })
		}
		t.Logf("TYPING input source put back to %s (US enabled by us: %v)", was, sel == 2)
	}()
	trace := filepath.Join(t.TempDir(), "trace")
	os.Setenv("DT_IME_TRACE", trace)
	defer os.Unsetenv("DT_IME_TRACE")
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := ui.NewScratchWorkspace(root, map[string]string{"a.txt": "one\ntwo\n"}); err != nil {
		t.Fatal(err)
	}
	l, err := ui.OpenLoop(ui.LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a.txt", Font: testFont, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c := &tyClient{w: l.W}
	var win uintptr
	switch h := os.Getenv("KM_HOST"); h {
	case "standalone":
		go func() { _ = Run(c, Options{Title: "typing row", Width: 800, Height: 600}) }()
		if !waitFor(5*sec, func() bool { onMainWait(func() { win = kmGioWindow() }); return win != 0 }) {
			t.Fatal("standalone window not up")
		}
	case "", "embedded": // unset: embedded, as zzSetupHost (the guest run sets no KM_HOST)
		onMainWait(func() { win = dthWindowNew(900, 600) })
		defer onMainWait(func() { dthWindowClose(win) })
		host := &hostSide{focus: map[string][]bool{}}
		b := NewView(c, host.options("T", win))
		defer func() { b.Close(); time.Sleep(sec) }()
		b.SetFrame(0, 0, 900, 600)
		waitFor(5*sec, func() bool { f, _, _, _, _ := c.snap(); return f > 0 })
		b.Focus()
	default:
		t.Fatalf("KM_HOST=%q: set standalone or embedded", h)
	}
	if !waitFor(10*sec, func() bool { _, _, _, text, focus := c.snap(); return focus == "file" && text == "one\ntwo\n" }) {
		_, _, _, text, focus := c.snap()
		t.Fatalf("the file did not load or has no keyboard: focus %q text %q", focus, text)
	}
	tap := func(code uint16, f uint64, mod ...uint16) {
		onMainWait(func() {
			for _, m := range mod {
				kmCG(m, true, true, f)
			}
			kmCG(code, true, false, f)
		})
		time.Sleep(20 * time.Millisecond)
		onMainWait(func() {
			kmCG(code, false, false, f)
			for _, m := range mod {
				kmCG(m, false, true, 0)
			}
		})
		time.Sleep(30 * time.Millisecond)
	}
	traceCount := func() (frames, keys int) {
		b, _ := os.ReadFile(trace)
		for _, ln := range strings.Split(string(b), "\n") {
			switch {
			case strings.HasSuffix(ln, " frame") || ln == "frame":
				frames++
			case strings.Contains(ln, "gio key "):
				keys++
			}
		}
		return
	}
	for _, round := range []struct {
		name, focus string
		open        func()
	}{
		{"file", "file", func() {}},
		{"comment box", "comment", func() { tap(8, dthCtrl|1<<19, 59, 58) }}, // ctrl-alt-C
		{"find field", "find", func() { tap(3, dthCmd, 55) }},                // cmd-F
	} {
		round.open()
		if !waitFor(3*sec, func() bool { _, _, _, _, focus := c.snap(); return focus == round.focus }) {
			_, _, _, _, focus := c.snap()
			t.Errorf("%s: the keyboard is in %q", round.name, focus)
			continue
		}
		time.Sleep(sec)
		f0, s0, r0, text0, _ := c.snap()
		g0, k0 := traceCount()
		var typed strings.Builder
		for i := range 200 {
			ch := byte('a' + i%26)
			typed.WriteByte(ch)
			tap(tyLetters[ch], 0)
		}
		time.Sleep(1500 * time.Millisecond)
		f1, s1, r1, text1, _ := c.snap()
		g1, k1 := traceCount()
		t.Logf("TYPING %s %s: client frames %d, Strokes %d, KeyReleases %d, Gio frames %d, keys drained %d, text +%d runes, typed as sent %v",
			os.Getenv("KM_HOST"), round.name, f1-f0, s1-s0, r1-r0, g1-g0, k1-k0, len([]rune(text1))-len([]rune(text0)), strings.Contains(text1, typed.String()))
		tap(53, 0) // Escape: the box closes, the file has the keyboard
		time.Sleep(500 * time.Millisecond)
	}
}
