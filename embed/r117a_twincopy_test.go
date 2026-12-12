package embed

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// R117 A, the front's ruling: an item paints the removed rows of its
// neighbours that fall in its context lines (here after Show-more expands line
// 10's excerpt downward, since default context stops at neighbouring items), so
// one base line can be painted more than once (twin 1, base line 14: in the
// expanded item of line 10 and in line 14's own item). A comment made on a copy
// and one made on the original land on that same base line, each once: one
// delivery of the two, and every painted row of the line counts the two
// comments (2), never one per row or one twice; the other twin (base line 16)
// counts none.
func TestTwinCopyAndOriginalLandOnOneBaseLine(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "", ev12Size(1000, 1400)) // the whole file's items on one screen
	p.into(ev12Removed, r4File)
	// Expand line 10's excerpt downward via Show-more (ctrl-alt-down) so it also
	// paints base line 14's removed row as a copy.
	p.press(p.r4Line(10, "target new"), 1, 0)
	p.sf.key(port.KeyDown, port.ModCtrl|port.ModAlt)
	p.frame()
	above14 := func() []ev12Row { // the removed rows painted right above a row of line 14
		rows := p.scr.read()
		var out []ev12Row
		for k := 1; k < len(rows); k++ {
			if ev12Numbered(14)(rows[k]) && strings.Contains(rows[k].text, "twin new") && strings.Contains(rows[k-1].text, "−twin old") {
				out = append(out, rows[k-1])
			}
		}
		return out
	}
	if n := len(above14()); n < 2 {
		t.Fatalf("premise: base line 14 is painted %d times, want a copy and the original; the screen:\n%s", n, p.scr)
	}
	p.press(p.r4Old("twin old", 0), 1, 0) // the copy: in line 10's expanded item, above its line 14
	p.say("on the copy")
	p.press(p.r4Old("twin old", 2), 1, 0) // the original: line 14's own item (index 1 is line 16 in line 10's expanded item)
	p.say("on the original")
	p.send()
	want := func(body string) ev12Want {
		w := r4Base1(14, "twin old\n")
		w.body = body
		return w
	}
	p.wantOne(want("on the copy"), want("on the original"))
	p.frame()
	rows := above14()
	for _, r := range rows {
		if !strings.HasPrefix(r.text, "2−twin old") {
			t.Errorf("a painted row of base line 14 reads %q, want the two comments counted once (2); the screen:\n%s", r.text, p.scr)
		}
	}
	all, sixteen := p.scr.read(), 0
	for k := 1; k < len(all); k++ {
		if ev12Numbered(16)(all[k]) && strings.Contains(all[k].text, "twin new") && strings.Contains(all[k-1].text, "−twin old") {
			sixteen++
			if !strings.HasPrefix(all[k-1].text, "−") {
				t.Errorf("a painted row of base line 16 reads %q, want no comment counted on it", all[k-1].text)
			}
		}
	}
	if sixteen == 0 {
		t.Errorf("premise: base line 16 is not painted; the screen:\n%s", p.scr)
	}
}
