package reviewdoc

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Reviewer (R104): the one ignored line with 1, 3 and 50 folders, and
// non-ASCII folder names (composed and decomposed, as macOS keeps them).

func zzRevIgnoredLine(t *testing.T, ign []changeset.IgnoredPath) string {
	t.Helper()
	cs := synth(t, "base1", fixedBase(), fixedTarget())
	cs.Ignored, cs.IgnoredAsOf = ign, time.Date(2026, 11, 26, 9, 7, 0, 0, time.Local)
	d, err := Build(build(t, cs), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	var line string
	for _, row := range d.Rows {
		for _, l := range RowLines(row) {
			if strings.Contains(l.Text, "ignored path") {
				n++
				line = l.Text
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d ignored lines", n)
	}
	return line
}

func TestZZRevIgnoredLineFolders(t *testing.T) {
	for _, k := range []int{1, 3, 50} {
		var ign []changeset.IgnoredPath
		for i := range k {
			p := fmt.Sprintf("zf%02d/", i)
			ign = append(ign, changeset.IgnoredPath{Path: p, Group: p})
		}
		line := zzRevIgnoredLine(t, ign)
		wantN := fmt.Sprintf("%d ignored paths are not shown", k)
		if k == 1 {
			wantN = "1 ignored path is not shown"
		}
		if !strings.HasPrefix(line, wantN) || !strings.Contains(line, "as of 09:07") || !strings.Contains(line, "zf00/ (folder)") {
			t.Errorf("%d folders: %q", k, line)
		}
		if k == 50 && (!strings.Contains(line, "and 46 more") || strings.Contains(line, "zf04/") || len(line) > 200) {
			t.Errorf("50 folders: %q", line)
		}
		if k == 3 && !strings.Contains(line, "zf02/ (folder)") {
			t.Errorf("3 folders: %q", line)
		}
	}
}

func TestZZRevIgnoredLineNonASCII(t *testing.T) {
	for _, name := range []string{"café/", "café/", "日本語/", "build out/"} {
		line := zzRevIgnoredLine(t, []changeset.IgnoredPath{{Path: name, Group: name}})
		t.Logf("%q -> %q", name, line)
		if strings.Contains(line, `\u`) || strings.Contains(line, `\x`) {
			t.Errorf("a plain non-ASCII folder name is escaped beyond reading: %q", line)
		}
	}
}
