package reviewdoc

import (
	"fmt"
	"strings"
	"testing"
)

// R114 landing 2 (its fallback): every file's head says +N -M, the lines
// all its items add and remove, whatever lane or run they are in.

func r114Funcs(prefix string, n, v int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "func %s%d() int {\n\treturn %d\n}\n\n", prefix, i, v)
	}
	return b.String()
}

func TestR114FileLinesAreTheFilesItemsTogether(t *testing.T) {
	base := tree{
		"app/split.go": []byte("package app\n\n" + r114Funcs("S", 3, 1)),
		"app/crlf.txt": []byte("a\r\nb\r\nc\r\n"),
		"app/cr.txt":   []byte("a\rb\rc\r"),
	}
	target := tree{
		"app/split.go": []byte("package app\n\n" + r114Funcs("S", 3, 2)),
		"app/crlf.txt": []byte("a\r\nB\r\nc\r\nd\r\n"),
		"app/cr.txt":   []byte("a\rB\rc\rd\re\r"),
	}
	d := r114Doc(t, base, target, Options{})
	items := 0
	sa, sr := 0, 0
	for _, it := range d.Items {
		if it.NewPath == "app/split.go" {
			items++
			x, y := it.ChangedLines()
			sa, sr = sa+x, sr+y
		}
	}
	if a, r := d.FileLines("app/split.go"); items != 3 || a != 3 || r != 3 || a != sa || r != sr {
		t.Errorf("app/split.go: %d items; file lines +%d -%d, items +%d -%d, want +3 -3", items, a, r, sa, sr)
	}
	for p, want := range map[string][2]int{"app/crlf.txt": {2, 1}, "app/cr.txt": {3, 1}} {
		if a, r := d.FileLines(p); a != want[0] || r != want[1] {
			t.Errorf("%s: +%d -%d, want +%d -%d", p, a, r, want[0], want[1])
		}
	}
	if a, r := d.FileLines("no/such/file"); a != 0 || r != 0 {
		t.Errorf("a file not in the review: +%d -%d", a, r)
	}
}
