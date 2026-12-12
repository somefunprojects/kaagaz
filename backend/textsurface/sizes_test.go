package textsurface_test

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// The code size is a theme role (R47(4)): the same editor framed at 14 px
// and, switched at run time, at 28 px. At 28 a character takes two cells
// and a row two cells, the gutter widens with the digits, the status strip doubles (R78), and the caret
// stays at the start of line 1; back at 14 the frame is the first one again.
func TestFramesUnderTwoCodeSizes(t *testing.T) {
	ed, s := editor(t, "hello\nworld\nthree\n")
	small := s.Dump()
	for _, want := range []string{"     1 hello\n", "     2 world\n", "     3 three\n", "00 bg:curline 7-39  caret:accent 7\n"} {
		if !strings.Contains(small, want) {
			t.Errorf("14 px frame lacks %q:\n%s", want, small)
		}
	}
	th := rigTheme
	th.Code = port.FontSpec{Family: "Go Mono", Size: 28}
	ed.SetTheme(th)
	s.Frame(time.Now().Add(time.Minute))
	big := s.Dump()
	for _, want := range []string{
		"         1    h e l l o\n\n", // two cells a character, two a row
		"         2    w o r l d\n\n",
		"   L n   1 ,   C o l   1\n", // the status strip and its text at twice the size too (R78): line 3 is under it
		"00 bg:curline 14-39  rule:accent 14  face:x2 9-10  face:x2 14-23  scroll:thumb:#303133 38  tick-caret:square:accent 39\n", // the caret at the start of line 1; number and text in the doubled face; the text is taller than the view: the scrollbar
		"01 bg:curline 14-39  rule:accent 14\n",
	} {
		if !strings.Contains(big, want) {
			t.Errorf("28 px frame lacks %q:\n%s", want, big)
		}
	}
	th.Code.Size = 14
	ed.SetTheme(th)
	s.Frame(time.Now().Add(time.Minute))
	if again := s.Dump(); again != small {
		t.Errorf("back at 14 px the frame differs:\n%s\nwas:\n%s", again, small)
	}
}
