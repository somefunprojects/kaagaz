package changeset_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Front's ruling 5: the ignored line stays (one bounded git call and an
// mtime check of the local rule files), and dropIgnoredMarks keeps
// dropping ticks on paths now ignored. The line is read as the review
// document says it (reviewdoc rows, as `kgz review text` prints them).

func walkLedger(t *testing.T, cs *changeset.ChangeSet) *ledger.Ledger {
	t.Helper()
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// docText is every row of d as the review's text says it.
func docText(d *reviewdoc.Doc) string {
	var b strings.Builder
	for _, row := range d.Rows {
		b.WriteString(reviewdoc.Text(reviewdoc.RowLines(row)))
		b.WriteString("\n")
	}
	return b.String()
}

func walkDoc(t *testing.T, cs *changeset.ChangeSet) *reviewdoc.Doc {
	t.Helper()
	d, err := reviewdoc.Build(walkLedger(t, cs), nil, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// ignoredLine is the document's ignored line, "" when it has none.
func ignoredLine(d *reviewdoc.Doc) string {
	if len(d.Rows) == 0 {
		return ""
	}
	if r, ok := d.Rows[len(d.Rows)-1].(*reviewdoc.IgnoredRow); ok {
		return reviewdoc.Text(reviewdoc.RowLines(r))
	}
	return ""
}

// touch sets p's times d from now.
func (f *walkFix) touch(p string, d time.Duration) {
	f.t.Helper()
	at := time.Now().Add(d)
	if err := os.Chtimes(f.abs(p), at, at); err != nil {
		f.t.Fatal(err)
	}
}

// The count line: the last row counts the ignored paths left out, an
// ignored folder once. KEEP.
func TestR117bWalkIgnoredCountLine(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "*.log\nbuild/\n")
	f.write("a.txt", "a\n")
	f.commit()
	f.write("a.txt", "b\n")
	f.write("x.log", "x\n")
	f.write("y.log", "y\n")
	f.write("build/o.o", "o\n")
	f.write("build/deep/p.o", "p\n")
	line := ignoredLine(walkDoc(t, f.load()))
	if !strings.HasPrefix(line, "3 ignored paths are not shown") || !strings.Contains(line, "build/") {
		t.Fatalf("ignored line %q, want 3 paths with build/ once", line)
	}
}

// "local ignore rules changed": .git/info/exclude modified after the base
// ends the line with claim.LocalRulesChanged; not modified, it does not.
// KEEP.
func TestR117bWalkLocalIgnoreRulesChanged(t *testing.T) {
	for _, changed := range []bool{false, true} {
		name := "unchanged"
		if changed {
			name = "changed"
		}
		t.Run(name, func(t *testing.T) {
			f := newWalkFix(t)
			f.write("a.txt", "a\n")
			f.write(".git/info/exclude", "*.tmp\n")
			f.touch(".git/info/exclude", -48*time.Hour)
			f.commit()
			f.write("y.tmp", "t\n")
			if changed {
				f.write(".git/info/exclude", "*.tmp\nsecret.txt\n")
				f.write("secret.txt", "hidden by a local rule\n")
				f.touch(".git/info/exclude", time.Hour)
			}
			line := ignoredLine(walkDoc(t, f.load()))
			if line == "" {
				t.Fatal("no ignored line")
			}
			// 3b: the one line is "local git settings changed" (front: one
			// line, same mechanism); edited from claim's old constant
			if got := strings.Contains(line, "local git settings changed"); got != changed || claim.LocalRulesChanged != "local git settings changed" {
				t.Errorf("ignored line %q: says %q = %v, want %v", line, "local git settings changed", got, changed)
			}
		})
	}
}

// Ruling 5's follow-on: the same mtime check covers the hooks folder and
// .git/config, said as "local git settings changed", ignored paths or
// none. Today a hook or config change says nothing. NAMED CHANGE.
func TestR117bWalkLocalGitSettingsChanged(t *testing.T) {
	namedChange(t)
	for _, tc := range []struct {
		name   string
		change func(f *walkFix)
	}{
		{"hook", func(f *walkFix) {
			f.writeMode(".git/hooks/pre-commit", "#!/bin/sh\nexit 0\n", 0o755)
			f.touch(".git/hooks/pre-commit", time.Hour)
			f.touch(".git/hooks", time.Hour)
		}},
		{"config", func(f *walkFix) {
			f.git("config", "core.hooksPath", "/dev/null")
			f.touch(".git/config", time.Hour)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWalkFix(t)
			f.write("a.txt", "a\n")
			f.commit()
			f.write("a.txt", "b\n")
			if text := docText(walkDoc(t, f.load())); strings.Contains(text, "local git settings changed") {
				t.Fatalf("before the change the review says it:\n%s", text)
			}
			tc.change(f)
			if text := docText(walkDoc(t, f.load())); !strings.Contains(text, "local git settings changed") {
				t.Errorf("after a %s change the review does not say \"local git settings changed\":\n%s", tc.name, text)
			}
		})
	}
}

// dropIgnoredMarks: a tick on a file that a local rule then ignores is
// dropped quietly: not a lapsed mark, not counted, and the ignored line
// names the path. KEEP.
func TestR117bWalkTickOnNowIgnoredPathIsDropped(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("a.txt", "b\n")
	f.write("notes.txt", "agent notes\n")
	store := reviewdoc.NewMemStore()
	s, err := reviewdoc.Open(store, walkLedger(t, f.load()), reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var ticked bool
	for _, it := range s.Doc().Items {
		if it.NewPath == "notes.txt" {
			if err := s.Mark(it.Content); err != nil {
				t.Fatal(err)
			}
			ticked = true
		}
	}
	if !ticked {
		t.Fatal("premise: no item for notes.txt")
	}
	f.write(".git/info/exclude", "notes.txt\n")
	if err := s.Reload(walkLedger(t, f.load())); err != nil {
		t.Fatal(err)
	}
	d := s.Doc()
	for _, row := range d.Rows {
		if lr, ok := row.(*reviewdoc.LapsedRow); ok {
			for _, m := range lr.Marks {
				if strings.Contains(m.Title, "notes.txt") {
					t.Errorf("the tick on now-ignored notes.txt is a lapsed mark: %+v", m)
				}
			}
		}
	}
	if p := d.Progress(); p.LapsedItems != 0 || p.Total != 1 {
		t.Errorf("progress %+v, want the one item of a.txt and nothing lapsed", p)
	}
	if line := ignoredLine(d); !strings.HasPrefix(line, "1 ignored path is not shown") {
		t.Errorf("ignored line %q, want notes.txt counted", line)
	}
}
