package gounits

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// unitLines is the new lines of each unit of nf, and whether the unit holds
// the file's creation.
func unitLines(nf *changeset.FileChange) (lines []string, creation []bool) {
	for _, u := range nf.Units {
		var b strings.Builder
		has := false
		for _, i := range u {
			c := nf.Changes[i]
			has = has || c.Kind == changeset.KindAdd
			for _, h := range c.Hunks {
				b.Write(h.New)
			}
		}
		lines, creation = append(lines, b.String()), append(creation, has)
	}
	return lines, creation
}

// An added Go file's package clause and imports are one unit; its creation
// stays a unit of its own, with no lines (front, 2026-12-14, the second
// form: the creation joined into a row with lines made a third kind of
// place for marks, and was parked). Its other declarations are units as
// before.
func TestAddedFilePackageAndImportsAreOneUnit(t *testing.T) {
	f := fileChange(t, "p/n.go", "", "package p\n\nimport \"strings\"\n\nimport \"os\"\n\ntype T struct{}\n\nfunc F() string { return strings.ToUpper(os.Args[0]) }\n")
	nf := checkSplit(t, f)
	lines, creation := unitLines(nf)
	if len(lines) != 4 {
		t.Fatalf("%d units, want 4 (the creation; package and imports; type T; func F): %q", len(lines), lines)
	}
	seen := false
	for i, l := range lines {
		switch {
		case creation[i]:
			if l != "" {
				t.Errorf("the creation's unit holds lines: %q", l)
			}
		case strings.Contains(l, "package p"):
			seen = true
			for _, w := range []string{`import "strings"`, `import "os"`} {
				if !strings.Contains(l, w) {
					t.Errorf("the package unit lacks %q: %q", w, l)
				}
			}
			if strings.Contains(l, "type T") || strings.Contains(l, "func F") {
				t.Errorf("the package unit holds a declaration: %q", l)
			}
		}
	}
	if !seen {
		t.Errorf("no unit holds the package clause: %q", lines)
	}
}

// With no imports the package clause is a unit alone, as before.
func TestAddedFileWithNoImports(t *testing.T) {
	nf := checkSplit(t, fileChange(t, "p/n.go", "", "package p\n\nfunc F() {}\n"))
	if lines, _ := unitLines(nf); len(lines) != 3 {
		t.Fatalf("%d units, want 3 (the creation; package; func F): %q", len(lines), lines)
	}
}

// A changed file is cut as before: its package clause and an import are
// units of their own.
func TestChangedFilePackageAndImportStayApart(t *testing.T) {
	nf := checkSplit(t, fileChange(t, "p/n.go", "package p\n\nimport \"os\"\n\nvar _ = os.Args\n", "package q\n\nimport os2 \"os\"\n\nvar _ = os2.Args\n"))
	if len(nf.Units) != 3 {
		t.Fatalf("%d units, want 3 (package; import; var): %v", len(nf.Units), nf.Units)
	}
}
