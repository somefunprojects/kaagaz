package reviewdoc

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// R104: the ignored paths a change set names are one line at the end of
// the document, or nothing when there are none; marks recorded on what is
// now ignored lapse quietly (no row, not counted).

func ignoredDoc(t *testing.T, ignored []changeset.IgnoredPath, marks []Mark) *Doc {
	t.Helper()
	cs := synth(t, "base1", fixedBase(), fixedTarget())
	cs.Ignored = ignored
	d, err := Build(build(t, cs), marks, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestIgnoredRowNoneNoLine(t *testing.T) {
	d := ignoredDoc(t, nil, nil)
	for _, row := range d.Rows {
		if _, ok := row.(*IgnoredRow); ok {
			t.Fatal("an ignored row with nothing ignored")
		}
	}
	for _, row := range d.Rows {
		if txt := Text(RowLines(row)); strings.Contains(txt, "ignored path") {
			t.Errorf("a row says ignored: %s", txt)
		}
	}
}

func TestIgnoredRowOneLineLast(t *testing.T) {
	at := time.Date(2026, 11, 26, 14, 5, 0, 0, time.Local)
	ign := []changeset.IgnoredPath{
		{Path: ".cache/", Group: ".cache/"},
		{Path: "a.log"}, {Path: "b.log"},
		{Path: "out/", Group: "out/"}, // walked: holds a tracked file
		{Path: "out/x.o", Group: "out/"}, {Path: "out/y.o", Group: "out/"}, {Path: "out/gen/", Group: "out/"},
	}
	cs := synth(t, "base1", fixedBase(), fixedTarget())
	cs.Ignored, cs.IgnoredAsOf = ign[:3], at
	cs.Ignored = append(cs.Ignored, ign[4:]...)
	d, err := Build(build(t, cs), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	last, ok := d.Rows[len(d.Rows)-1].(*IgnoredRow)
	if !ok {
		t.Fatalf("last row %T", d.Rows[len(d.Rows)-1])
	}
	lines := RowLines(last)
	want := "6 ignored paths are not shown as of 14:05 (ignored folders not counted): out/ (2 and 1 folder), .cache/ (folder), 2 other files"
	if len(lines) != 1 || lines[0].Text != want || lines[0].Kind != LineIgnored {
		t.Errorf("line %+v\nwant %q", lines, want)
	}
	if g := IgnoredGroupLines(last, 2); len(g) != 3 || strings.TrimSpace(g[2]) != "and 1 more" {
		t.Errorf("opened, capped at 2: %q", g)
	}
	// a hostile name is one escaped token
	cs.Ignored = []changeset.IgnoredPath{{Path: "evil\n\x1b[31m/", Group: "evil\n\x1b[31m/"}}
	d, _ = Build(build(t, cs), nil, Options{})
	if l := RowLines(d.Rows[len(d.Rows)-1]); len(l) != 1 || strings.ContainsAny(l[0].Text, "\n\x1b") {
		t.Errorf("an ignored folder's name is not escaped: %+v", l)
	}
}

func TestIgnoredMarksLapseQuietly(t *testing.T) {
	d0 := ignoredDoc(t, nil, nil)
	marks := []Mark{
		{Scope: d0.Scope, Content: ContentID{1}, Place: Place{NewPath: "node_modules/", Kind: changeset.KindIgnored}, Title: "node_modules/"},
		{Scope: d0.Scope, Content: ContentID{2}, Place: Place{NewPath: "out/x.o", Kind: changeset.KindAdd}, Title: "out/x.o"},
		{Scope: d0.Scope, Content: ContentID{3}, Place: Place{NewPath: "gone.go", Kind: changeset.KindAdd}, Title: "gone.go"},
	}
	d := ignoredDoc(t, []changeset.IgnoredPath{{Path: "out/", Group: "out/"}}, marks)
	var lapsed *LapsedRow
	for _, row := range d.Rows {
		if r, ok := row.(*LapsedRow); ok {
			lapsed = r
		}
	}
	if lapsed == nil || lapsed.Count != 1 || lapsed.Marks[0].Title != "gone.go" {
		t.Errorf("want only the gone.go mark listed as lapsed; got %+v", lapsed)
	}
	if p := d.Progress(); p.Lapsed != 1 || p.LapsedListed != 1 {
		t.Errorf("progress counts marks on ignored paths: %+v", p)
	}
}

// TestIgnoredLineWithLocalMarks: Stage 0's local mark path (a mark settles
// only its items) keeps the ignored line last, one lapsed row before it,
// and marks on ignored paths uncounted: after marks, unmarks and reloads
// the session's document equals a full build.
func TestIgnoredLineWithLocalMarks(t *testing.T) {
	for seed := int64(1); seed <= 10; seed++ {
		ign := []changeset.IgnoredPath{{Path: "zzout/", Group: "zzout/"}, {Path: "x.log"}}
		ls := []*ledger.Ledger{equivScene(t, seed, 0, false), equivScene(t, seed, 1, false)}
		for _, l := range ls {
			l.ChangeSet.Ignored = ign
		}
		store := NewMemStore()
		s, err := Open(store, ls[0], Options{})
		if err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
		store.Put(Mark{Scope: s.Doc().Scope, Content: ContentID{7}, Place: Place{NewPath: "zzout/a.o", Kind: changeset.KindIgnored}, Title: "zzout/", At: at})
		store.Put(Mark{Scope: s.Doc().Scope, Content: ContentID{8}, Place: Place{NewPath: "x.log", Kind: changeset.KindAdd}, Title: "x.log", At: at})
		cur := 0
		r := rand.New(rand.NewSource(seed))
		check := func(what string) {
			t.Helper()
			d := s.Doc()
			equalDocs(t, what, d, fullOf(t, s, store))
			if _, ok := d.Rows[len(d.Rows)-1].(*IgnoredRow); !ok {
				t.Fatalf("%s: last row %T, want the ignored line", what, d.Rows[len(d.Rows)-1])
			}
			n := 0
			for _, row := range d.Rows {
				if lr, ok := row.(*LapsedRow); ok {
					n++
					for _, m := range lr.Marks {
						if m.Title == "zzout/" || m.Title == "x.log" {
							t.Fatalf("%s: a mark on an ignored path is listed", what)
						}
					}
				}
			}
			if n > 1 {
				t.Fatalf("%s: %d lapsed rows", what, n)
			}
		}
		if err := s.Reload(ls[cur]); err != nil {
			t.Fatal(err)
		}
		check("open")
		for step := 0; step < 40; step++ {
			d := s.Doc()
			it := d.Items[r.Intn(len(d.Items))]
			switch k := r.Intn(5); {
			case k < 2:
				s.Mark(it.Content)
			case k < 4:
				s.Unmark(it.Content)
			default:
				cur = 1 - cur
				if err := s.Reload(ls[cur]); err != nil {
					t.Fatal(err)
				}
			}
			check(fmt.Sprintf("seed %d step %d", seed, step))
		}
	}
}

// The ignored line ends with the local-rules phrase when the change set
// says git's local ignore files changed since the base, and only then.
func TestIgnoredLineLocalRulesPhrase(t *testing.T) {
	for _, changed := range []bool{false, true} {
		cs := synth(t, "base1", fixedBase(), fixedTarget())
		cs.Ignored, cs.LocalRulesChanged = []changeset.IgnoredPath{{Path: "x.log"}}, changed
		d, err := Build(build(t, cs), nil, Options{})
		if err != nil {
			t.Fatal(err)
		}
		got := RowLines(d.Rows[len(d.Rows)-1])[0].Text
		// R117 B 3b: the one line is "local git settings changed" (front's wording); edited
		if strings.HasSuffix(got, "; local git settings changed") != changed {
			t.Errorf("changed %v: %q", changed, got)
		}
	}
}
