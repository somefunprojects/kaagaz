package serve

import (
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui"
)

type r75Refusing struct{ open, shut bool }

func (o *r75Refusing) Open(string, int64, string) error {
	if o.open {
		return errors.New("refused")
	}
	return nil
}

func (o *r75Refusing) Close(string) error {
	if o.shut {
		return errors.New("refused")
	}
	return nil
}

// The generation rises whenever what gopls holds may have moved, also where
// revisions say the same (a file reopened, a send or close tried again), and
// only then.
func TestR75TheFeedsGeneration(t *testing.T) {
	var bufs []ui.Unsaved
	ov := &r75Refusing{}
	f := &feed{bufs: func() []ui.Unsaved { return bufs }, ov: ov, root: "/w"}
	var last uint64
	step := func(what string, moves bool, us ...ui.Unsaved) {
		t.Helper()
		bufs = us
		_, gen, _ := f.update()
		if (gen != last) != moves || gen < last {
			t.Fatalf("%s: generation %d after %d", what, gen, last)
		}
		last = gen
	}
	one := func(path string, s *buffer.Snapshot) ui.Unsaved { return ui.Unsaved{Path: path, Text: s} }
	a, reopened, md := one("a.go", snap("A")), one("a.go", snap("B")), one("n.md", snap("x"))
	if a.Text.Rev() != reopened.Text.Rev() {
		t.Fatal("setup: two buffers, one revision")
	}
	step("nothing", false)
	step("a text gopls is not fed", false, md)
	step("sent", true, a, md)
	step("the same", false, a)
	step("another text at the same revision", true, reopened)
	step("closed", true)
	step("still none", false)
	ov.open = true
	step("a send refused", false, a)
	step("refused again", false, a)
	ov.open = false
	step("sent again", true, a)
	ov.shut = true
	step("a close refused", false)
	step("refused again", false)
	step("unsaved again with the text still held", false, a)
	ov.shut = false
	step("closed again", true)
	step("settled", false)
}
