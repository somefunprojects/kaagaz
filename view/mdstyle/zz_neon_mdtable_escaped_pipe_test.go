package mdstyle

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Small finding: Cells() treats an escaped backslash before a pipe ("\\\\|")
// as a real cell separator, but Spans() checks s[k-1] != '\\' and leaves that
// separator pipe as Plain instead of Marker, so it is not dimmed in Prose Mode.
func TestZZNeonMdtableEscapedBackslashBeforePipeStaysPlain(t *testing.T) {
	line2 := "| a\\\\| b |"
	src := "| h1 | h2 |\n|---|---|\n" + line2 + "\n"
	var d Doc
	d.Update(buffer.New(rope.FromString(src), buffer.Options{}).Snapshot())
	if d.Line(2).Kind != TRow {
		t.Fatalf("line 2 kind = %d, want TRow", d.Line(2).Kind)
	}
	cells := Cells(line2)
	if len(cells) != 2 {
		t.Fatalf("setup: Cells(%q) = %v, want 2 cells split at the pipe after '\\\\'", line2, cells)
	}
	pipeCol := cells[0][1]
	if line2[pipeCol] != '|' {
		t.Fatalf("setup: line2[%d] = %q, want '|'", pipeCol, line2[pipeCol])
	}
	spans, _ := d.Spans(2)
	for _, sp := range spans {
		if pipeCol >= sp.From && pipeCol < sp.To {
			if sp.Style != Marker {
				t.Errorf("separator pipe at col %d in %q has style %d, want Marker (%d)", pipeCol, line2, sp.Style, Marker)
			}
			return
		}
	}
	t.Fatalf("col %d not covered by spans %+v", pipeCol, spans)
}
