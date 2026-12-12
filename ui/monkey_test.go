package ui

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
)

// watchdog fails the test, with every goroutine's stack, if progress stops
// moving: a deadlock or a hang must not look like a slow test.
func watchdog(t *testing.T, progress *atomic.Int64) (stop func()) {
	done := make(chan struct{})
	go func() {
		last, still := int64(-1), 0
		for {
			select {
			case <-done:
				return
			case <-time.After(time.Second):
			}
			if n := progress.Load(); n != last {
				last, still = n, 0
				continue
			}
			if still++; still >= 60 {
				buf := make([]byte, 1<<20)
				buf = buf[:runtime.Stack(buf, true)]
				fmt.Fprintf(os.Stderr, "MONKEY HUNG after %d events\n%s\n", last, buf)
				os.Exit(3)
			}
		}
	}()
	return func() { close(done) }
}

var monkeyTexts = []string{"a", "x", " ", "\n", "\t", "func ", "é", "日本", "👍🏽", "m", "n", "p", "why?", "rename w to width", "// note\n", "}", "\r\n", "é"}

func randPoint(r *rand.Rand, size port.Point) port.Point {
	switch r.Intn(8) {
	case 0:
		return port.Point{X: -50 + r.Float32()*100, Y: -50 + r.Float32()*100}
	case 1:
		return port.Point{X: size.X/2 + r.Float32()*6 - 3, Y: r.Float32() * size.Y} // the divider
	}
	return port.Point{X: r.Float32() * (size.X + 20), Y: r.Float32() * (size.Y + 20)}
}

// chaos is one random event of any kind.
func (s *surface) chaos(r *rand.Rand, l *Loop) {
	d := s.driver()
	mods := []port.Mods{0, 0, 0, port.ModShift, port.ModCmd, port.ModAlt, port.ModCmd | port.ModShift, port.ModCmd | port.ModAlt, port.ModCtrl}
	m := mods[r.Intn(len(mods))]
	switch k := r.Intn(100); {
	case k < 22:
		d.Type(monkeyTexts[r.Intn(len(monkeyTexts))])
	case k < 40:
		keys := []port.Key{port.KeyLeft, port.KeyRight, port.KeyUp, port.KeyDown, port.KeyHome, port.KeyEnd, port.KeyPageUp, port.KeyPageDown,
			port.KeyBackspace, port.KeyDelete, port.KeyEnter, port.KeyTab, port.KeyEscape, port.KeyF2, port.KeyF3, port.KeyF4}
		d.Key(keys[r.Intn(len(keys))], m)
	case k < 55:
		runes := []rune("KKKJS12RZACVXD[]/0=-")
		d.Chord(runes[r.Intn(len(runes))], m)
	case k < 58:
		d.Key(port.KeyEnter, port.ModCmd|m&port.ModShift)
	case k < 68:
		p := randPoint(r, s.size)
		s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1 + r.Intn(3), Mods: m &^ port.ModCmd})
		for range r.Intn(4) {
			s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: randPoint(r, s.size)})
		}
		if r.Intn(10) > 0 { // sometimes the release never comes
			s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: randPoint(r, s.size)})
		}
	case k < 70:
		s.w.Event(s.h, port.PointerEvent{Kind: port.PointerKind(r.Intn(4)), Pos: randPoint(r, s.size)})
	case k < 78:
		s.w.Event(s.h, port.ScrollEvent{Pos: randPoint(r, s.size), Delta: port.Point{X: r.Float32()*400 - 200, Y: r.Float32()*4000 - 2000}, Precise: r.Intn(2) == 0})
	case k < 82:
		sizes := []port.Point{{X: 1100, Y: 800}, {X: 1, Y: 1}, {X: 0, Y: 0}, {X: 40, Y: 30}, {X: 130, Y: 90}, {X: 6000, Y: 4000}, {X: 300, Y: 2000}, {X: 2500, Y: 70}, {X: 640, Y: 480}}
		s.size = sizes[r.Intn(len(sizes))]
	case k < 84:
		s.w.Event(s.h, port.FocusEvent{Focused: r.Intn(2) == 0})
	case k < 86:
		s.w.Event(s.h, port.PasteEvent{Text: monkeyTexts[r.Intn(len(monkeyTexts))] + "pasted"})
	case k < 88:
		ti := s.w.TextInput()
		n := ti.Len()
		a, b := r.Intn(n+2), r.Intn(n+2)
		switch r.Intn(4) {
		case 0:
			ti.SetSelection(a, b)
		case 1:
			ti.SetMarkedRange(min(a, b), max(a, b))
		case 2:
			ti.ReplaceText(min(a, b), min(max(a, b), min(a, b)+3), "ime")
		default:
			ti.TextForRange(a, b)
			ti.CaretGeom()
			ti.MarkedRange()
		}
	case k < 92:
		l.Agent.RunPending()
	case k < 94:
		l.Agent.Revise(Sample)
	case k < 96:
		// another program writes the file
		p := filepath.Join(s.w.cfg.Root, Sample)
		if data, err := os.ReadFile(p); err == nil {
			os.WriteFile(p, append(data, []byte(fmt.Sprintf("// foreign %d\n", r.Intn(1000)))...), 0o644)
		}
	case k < 98:
		s.w.Event(s.h, port.FocusEvent{Focused: true})
		d.Key(port.KeyEscape, 0)
		d.Chord('\\', port.ModAlt)
	default:
		time.Sleep(time.Duration(r.Intn(3)) * time.Millisecond)
	}
}

// TestMonkeyChaos throws random events of every kind at the window: keys
// and shortcuts, text, the input method's calls, clicks, drags, scrolls,
// sizes from nothing to huge, focus changes, the agent's turns and other
// programs writing the file. Nothing may panic or hang, every frame must
// close what it opened, and the texts must stay valid.
func TestMonkeyChaos(t *testing.T) {
	seeds, events := 4, 3500
	if testing.Short() {
		seeds, events = 2, 600
	}
	var progress atomic.Int64
	defer watchdog(t, &progress)()
	for seed := 1; seed <= seeds; seed++ {
		l, _ := newLoop(t)
		s := newSurface(t, l.W)
		r := rand.New(rand.NewSource(int64(seed)))
		for i := 0; i < events; i++ {
			s.chaos(r, l)
			progress.Add(1)
			if r.Intn(3) > 0 {
				s.frame()
			}
			if i%500 == 499 {
				if !utf8.ValidString(l.W.Text()) || !utf8.ValidString(l.W.ReviewText()) {
					t.Fatalf("seed %d event %d: a pane holds invalid text", seed, i)
				}
			}
		}
		// back to a usable state: a normal size, the window focused
		s.size = port.Point{X: 1100, Y: 800}
		s.w.Event(s.h, port.FocusEvent{Focused: true})
		l.Agent.RunPending()
		s.settle()
		if n, last := l.W.Panics(); n != 0 {
			t.Fatalf("seed %d: %d internal errors: %s", seed, n, last)
		}
		// every comment the book holds: on the files' text (List) and on
		// removed lines (ListBase, which List leaves out); a click on a
		// removed row of the review pane makes one when the pane shows it
		sum, file, base := l.W.Summary(), len(l.Book.List("")), len(l.Book.ListBase(""))
		if sum.Comments != file+base {
			t.Fatalf("seed %d: summary %+v, book has %d comments (%d on files, %d on removed lines)", seed, sum, file+base, file, base)
		}
		if err := l.Close(); err != nil {
			t.Fatalf("seed %d: close: %v", seed, err)
		}
		t.Logf("seed %d: %+v", seed, sum)
	}
}

// stripAgent removes the lines another actor wrote: what is left of the
// file is what the user typed into the sample.
func stripAgent(text string) string {
	var b strings.Builder
	for _, l := range strings.SplitAfter(text, "\n") {
		if !strings.Contains(l, "NOTE(agent)") {
			b.WriteString(l)
		}
	}
	return b.String()
}

// TestMonkeyTypingSurvives is the model test: the user types lines at the
// start and the end of the file while everything else goes on around the
// typing (comments, sends, the agent writing the same file on disk, another
// program inserting lines, saves, overwrites after a conflict, marks,
// clicks in the other pane, resizes). At every check the file's text, less
// the lines other actors wrote, must be exactly what was typed: no merge and
// no pane may lose or move a keystroke.
func TestMonkeyTypingSurvives(t *testing.T) {
	seeds, events := 4, 1800
	if testing.Short() {
		seeds, events = 2, 300
	}
	var progress atomic.Int64
	defer watchdog(t, &progress)()
	for seed := 1; seed <= seeds; seed++ {
		l, _ := newLoop(t)
		s := newSurface(t, l.W)
		d := s.driver()
		r := rand.New(rand.NewSource(int64(100 + seed)))
		model := SampleText
		home := func() { // the keys go to the sample, whatever was open or focused
			s.w.Event(s.h, port.FocusEvent{Focused: true})
			d.Key(port.KeyEscape, 0)
			s.w.Run(s.h, CmdFilePane) // the file side (cmd-1 retired with tabs-a)
			if s.w.cur.path != Sample {
				s.w.show(s.w.tabs[Sample])
			}
		}
		// Another writer reads the file, changes it and writes it back. If a
		// save of ours lands in between, that writer has overwritten it: its
		// lost update, which the editor then shows faithfully as that
		// writer's deletion. The model is about the editor, so the other
		// writers here wait for a save in flight, as a careful one would.
		quiet := func() {
			for _, tb := range s.w.tabs {
				tb.doc.WaitSave()
			}
		}
		merges, conflicts := 0, 0
		for i := 0; i < events; i++ {
			progress.Add(1)
			switch k := r.Intn(100); {
			case k < 22: // type a line at the end
				home()
				d.Key(port.KeyDown, port.ModCmd)
				tok := fmt.Sprintf("// typed %d-%d é\n", seed, i)
				d.Type(tok)
				model += tok
			case k < 34: // and at the start
				home()
				d.Key(port.KeyUp, port.ModCmd)
				tok := fmt.Sprintf("// top %d-%d\n", seed, i)
				d.Type(tok)
				model = tok + model
			case k < 46: // a comment on some line: a request, or a question
				home()
				d.Key(port.KeyUp, port.ModCmd)
				d.Keys(port.KeyDown, 0, r.Intn(60))
				d.Chord('K', 0)
				if r.Intn(2) == 0 {
					d.Type(fmt.Sprintf("please look at this %d", i))
				} else {
					d.Type(fmt.Sprintf("why %d?", i))
				}
				if r.Intn(8) > 0 {
					d.Key(port.KeyEnter, 0)
				} // else the box stays open: home() cancels it later
			case k < 52:
				home()
				d.Press("ctrl-alt-enter")
			case k < 60:
				quiet()
				if l.Agent.RunPending() > 0 {
					merges++
				}
			case k < 63:
				quiet()
				l.Agent.Revise(Sample)
			case k < 67: // another program inserts a line into the file
				quiet()
				p := filepath.Join(s.w.cfg.Root, Sample)
				if data, err := os.ReadFile(p); err == nil {
					lines := strings.SplitAfter(string(data), "\n")
					at := r.Intn(len(lines))
					out := strings.Join(lines[:at], "") + fmt.Sprintf("// NOTE(agent): foreign %d\n", i) + strings.Join(lines[at:], "")
					if !strings.HasSuffix(strings.Join(lines[:at], ""), "\n") && at > 0 {
						continue // not at a line start: leave the file alone
					}
					os.WriteFile(p+".tmp", []byte(out), 0o644)
					os.Rename(p+".tmp", p)
				}
			case k < 73:
				home()
				d.Chord('S', 0)
			case k < 76:
				home()
				if s.w.Document().DiskConflict() {
					conflicts++
				}
				d.Chord('S', port.ModShift) // after a conflict: keep mine
			case k < 82: // the review pane: move, mark, come back
				d.Chord('R', port.ModAlt)
				// keys, not letters: in the code view letters type into the file
				for range 1 + r.Intn(3) {
					switch r.Intn(3) {
					case 0:
						d.Keys(port.KeyDown, 0, 1+r.Intn(8))
					case 1:
						d.Key(port.KeyUp, 0)
					default:
						d.Press("ctrl-alt-E")
					}
				}
				if r.Intn(2) == 0 {
					d.Chord('\\', port.ModAlt)
				}
			case k < 88: // clicks and scrolls in the review pane and the tray
				p := port.Point{X: s.size.X/2 + 10 + r.Float32()*s.size.X/2, Y: r.Float32() * s.size.Y}
				if r.Intn(3) == 0 {
					p = port.Point{X: r.Float32() * s.size.X / 2, Y: s.size.Y - 30 - r.Float32()*120}
				}
				if r.Intn(2) == 0 {
					d.Click(p, 1+r.Intn(2))
				} else {
					s.w.Event(s.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: r.Float32()*600 - 300}})
				}
			case k < 93:
				sizes := []port.Point{{X: 1100, Y: 800}, {X: 40, Y: 30}, {X: 3000, Y: 2000}, {X: 700, Y: 500}}
				s.size = sizes[r.Intn(len(sizes))]
			default:
				s.w.Event(s.h, port.FocusEvent{Focused: r.Intn(2) == 0})
			}
			s.frame()
			if i%60 == 59 || i == events-1 {
				s.size = port.Point{X: 1100, Y: 800}
				s.settle()
				got := stripAgent(s.w.tabs[Sample].ed.Text())
				if got != model {
					t.Fatalf("seed %d event %d: the file no longer holds what was typed.\n%s", seed, i, firstDiff(got, model))
				}
			}
		}
		if n, last := l.W.Panics(); n != 0 {
			t.Fatalf("seed %d: %d internal errors: %s", seed, n, last)
		}
		sum := l.W.Summary()
		t.Logf("seed %d: %d agent turns, %d conflicts seen, notes file %d bytes, %+v", seed, merges, conflicts,
			len(readFile(filepath.Join(s.w.cfg.Root, demoagent.Notes))), sum)
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func readFile(p string) string {
	data, _ := os.ReadFile(p)
	return string(data)
}

func firstDiff(got, want string) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	a, b := max(0, i-80), i+120
	return fmt.Sprintf("first difference at byte %d (lengths %d, %d)\n got: %q\nwant: %q", i, len(got), len(want), got[a:min(b, len(got))], want[a:min(b, len(want))])
}
