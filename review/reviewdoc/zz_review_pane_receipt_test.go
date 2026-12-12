package reviewdoc

import (
	"bytes"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// Adversarial review of 555c9e3 (what the review pane needs): receipts of
// the bytes shown (Shown, CheckShown, MarkShown), target offsets and
// Check's independence for them.

// Held (kept as a guard): target offsets at the ends of a file, after CR LF
// lines, without a final newline, and through the Go splitter.
func TestZZReviewPaneTargetOffsetsAtEdges(t *testing.T) {
	cases := []struct{ name, path, old, new string }{
		{"append no eol", "a.txt", "a\nb", "a\nb\nc"},
		{"drop last no eol", "a.txt", "a\nb\nc", "a\nb"},
		{"eol added", "a.txt", "a\nb", "a\nb\n"},
		{"eol removed", "a.txt", "a\nb\n", "a\nb"},
		{"crlf", "a.txt", "a\r\nb\r\nc\r\nd\r\n", "x\r\na\r\nb\r\nC\r\nd\r\ne\r\n"},
		{"mixed eol", "a.txt", "a\r\nb\nc\rd\n", "a\nb\r\nc\rd\nz"},
		{"first and last", "a.txt", "a\nb\nc\nd\ne\nf\ng\nh\n", "A\nb\nc\nd\ne\nf\ng\nH\n"},
		{"to empty", "a.txt", "a\n", ""},
		{"from empty", "a.txt", "", "a\n"},
		{"go", "p.go", "package p\n\nfunc a() {\n\tx()\n}\n\nfunc b() {\n\ty()\n}\n", "package p\n\nimport \"q\"\n\nfunc a() {\n\tq.X()\n\tx()\n}\n\nfunc b() {\n\tq.Y()\n}"},
	}
	for _, c := range cases {
		base, target := tree{c.path: []byte(c.old)}, tree{c.path: []byte(c.new)}
		d, err := Build(build(t, gounits.Split(synth(t, "base1", base, target))), nil, Options{})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if err := d.Covered(); err != nil {
			t.Fatalf("%s: not proved: %v", c.name, err)
		}
		tf := target[c.path]
		for _, it := range d.Items {
			for _, l := range it.Lines() {
				if l.Kind != LineNew || !it.Excerpts[l.Excerpt].Parts[l.Part].Lines {
					if l.TargetOff != -1 {
						t.Errorf("%s: %q has target offset %d", c.name, l.Text, l.TargetOff)
					}
					continue
				}
				pt := it.Excerpts[l.Excerpt].Parts[l.Part]
				if l.TargetOff < 0 || l.TargetOff+l.Len > len(tf) || !bytes.Equal(tf[l.TargetOff:l.TargetOff+l.Len], pt.New[l.Off:l.Off+l.Len]) {
					t.Errorf("%s: line %q: target offset %d", c.name, l.Text, l.TargetOff)
				}
				if l.TargetOff > 0 && tf[l.TargetOff-1] != '\n' && tf[l.TargetOff-1] != '\r' {
					t.Errorf("%s: line %q: target offset %d is not a line start", c.name, l.Text, l.TargetOff)
				}
				if l.Exact && (l.Len == 0 || pt.New[l.Off+l.Len-1] != '\n' || l.Len > 1 && pt.New[l.Off+l.Len-2] == '\r') {
					t.Errorf("%s: line %q is exact without a plain newline", c.name, l.Text)
				}
			}
		}
	}
}
