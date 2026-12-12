package mdstyle

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// A table line's wrapped rows hang under its first cell's text; other
// lines with pipes, and code, keep their container prefix as the hang.
func TestTableHangIsFirstCellText(t *testing.T) {
	src := "| a | b |\n|---|---|\n|   x | y\n| | z |\n\nplain | pipes\n\n```\n| in | code |\n```\n- | item\n"
	var d Doc
	d.Update(buffer.New(rope.FromString(src), buffer.Options{}).Snapshot())
	want := []int{2, 0, 4, 2, 0, 0, 0, 0, 0, 3, 2} // the closing fence keeps its own prefix
	for i, w := range want {
		if _, h := d.Spans(i); h != w {
			t.Errorf("line %d (kind %d): hang %d, want %d", i, d.Line(i).Kind, h, w)
		}
	}
}
