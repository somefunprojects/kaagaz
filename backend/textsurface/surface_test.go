package textsurface_test

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

var rigTheme = view.DefaultTheme(true)

var palette = textsurface.Palette{
	Names: map[port.Color]string{rigTheme.Canvas: "bg", rigTheme.Panel: "chrome",
		rigTheme.Tints.Selection: "sel", rigTheme.You: "accent", rigTheme.Tints.SelectedRow: "curline"},
	Plain: map[string]bool{"bg": true, "gutter": true, "chrome": true},
}

func editor(t *testing.T, text string) (*view.Editor, *textsurface.Surface) {
	ed := view.NewEditor(view.NewDocument(text, buffer.Options{}), port.FontSpec{Family: "Go Mono", Size: 14})
	ed.NoStats = true
	s := textsurface.New(ed, textsurface.Options{Cols: 40, Rows: 6, Palette: palette})
	s.Frame(time.Now().Add(time.Minute))
	return ed, s
}

func TestEditorFrame(t *testing.T) {
	_, s := editor(t, "hello\n世界 e\u0301!\n")
	got := s.Dump()
	for _, want := range []string{
		"     1 hello\n",
		"     2 世界 e\u0301!\n", // wide clusters take two cells, a combining mark joins its letter
		"00 bg:curline 7-39  caret:accent 7\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("frame lacks %q:\n%s", want, got)
		}
	}
	// a click on the right half of a cluster puts the caret after it
	s.Send(port.PointerEvent{Kind: port.PointerPress, Pos: s.CellCenter(1, 8), Clicks: 1},
		port.PointerEvent{Kind: port.PointerRelease, Pos: s.CellCenter(1, 8)})
	s.Frame(time.Now().Add(time.Minute))
	if !strings.Contains(s.Dump(), "01 bg:curline 7-39  caret:accent 9\n") {
		t.Errorf("after a click on the second half of 世 (col 8):\n%s", s.Dump())
	}
}

func TestShaperWidths(t *testing.T) {
	for s, n := range map[string]int{"a": 1, "世": 2, "e\u0301": 1, "👍🏽": 2, "🇯🇵": 2, "\u0301": 1, "ab世": 4} {
		if got := textsurface.Width(s); got != n {
			t.Errorf("Width(%q) = %d, want %d", s, got, n)
		}
	}
}
