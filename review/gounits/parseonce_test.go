package gounits

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Stage 2 L1: each side of a Go file is parsed once per load (Analyses).

func analysisSummary(a *Analysis) string {
	if a == nil {
		return "<nil>"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%q|%v|%v\n", a.Path, a.Problem, a.NewProblem, a.Generated)
	for _, s := range []*Side{a.Old, a.New} {
		if s == nil {
			b.WriteString("side <nil>\n")
			continue
		}
		fmt.Fprintf(&b, "side %d bytes %q\n", len(s.Src), s.Src)
		for _, d := range s.Decls {
			fmt.Fprintf(&b, "  %+v\n", struct {
				Key, Kind, Name string
				Names           []string
				Exported        bool
				Region          any
				Sig             string
			}{d.Key, d.Kind, d.Name, d.Names, d.Exported, d.Region, d.Sig})
		}
	}
	return b.String()
}

const p1Old = "package p\n\nfunc A() int { return 1 }\n\nfunc B() {}\n"
const p1New = "package p\n\nfunc A() int { return 2 }\n\n// B does.\nfunc B() { panic(1) }\n"

func testSet(t *testing.T) *changeset.ChangeSet {
	return &changeset.ChangeSet{Files: []*changeset.FileChange{
		fileChange(t, "a.go", p1Old, p1New),
		fileChange(t, "b.go", "", "package p\n\nvar X = 1\n"),
		fileChange(t, "c.go", "package p\n\nconst C = 1\n", ""),
		fileChange(t, "broken.go", p1Old, "package p\n\nfunc A( {\n"),
		fileChange(t, "notgo.txt", "a\nb\n", "a\nc\n"),
	}}
}

// TestParseOnceShared: SplitWith then the second user's Analyze over the
// split files parses each present side once, and every result is what
// Analyze alone makes.
func TestParseOnceShared(t *testing.T) {
	cs := testSet(t)
	// sides present and readable: a.go 2, b.go 1, c.go 1, broken.go 2
	an := NewAnalyses()
	p0 := parses.Load()
	split := SplitWith(cs, an)
	if got := parses.Load() - p0; got != 6 {
		t.Fatalf("SplitWith parsed %d sides, want 6", got)
	}
	if kept, _ := an.Stats(); kept != 4 {
		t.Fatalf("kept %d analyses, want 4 (the Go files)", kept)
	}
	got := make([]*Analysis, len(split.Files))
	p1 := parses.Load()
	for i, f := range split.Files {
		got[i] = an.Analyze(f)
	}
	if n := parses.Load() - p1; n != 0 {
		t.Fatalf("the second user parsed %d sides again, want 0", n)
	}
	if kept, handed := an.Stats(); handed != kept {
		t.Fatalf("handed %d of %d", handed, kept)
	}
	for i, f := range split.Files {
		if w, g := analysisSummary(Analyze(f)), analysisSummary(got[i]); w != g {
			t.Errorf("%s: shared analysis differs from Analyze:\n%s\nwant\n%s", f.Path(), g, w)
		}
	}
	// handed out once: a third user parses again, and gets the same
	p2 := parses.Load()
	again := an.Analyze(split.Files[0])
	if parses.Load()-p2 != 2 || again == got[0] {
		t.Fatalf("an analysis was handed out twice")
	}
	// the output of Split and SplitWith is the same change set
	if !reflect.DeepEqual(Split(cs), SplitWith(cs, NewAnalyses())) {
		t.Fatal("SplitWith's change set differs from Split's")
	}
}

// TestParseOnceStale: a file whose inputs differ between Split and the
// second user is parsed again: bytes changed in place (same slice), a
// different read of the file, a status or mode change, nil versus empty.
func TestParseOnceStale(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(f *changeset.FileChange) *changeset.FileChange
	}{
		{"bytes changed in place", func(f *changeset.FileChange) *changeset.FileChange {
			f.New.Data[len(f.New.Data)-3] = '9' // panic(9)
			return f
		}},
		{"same length, other content, new slice", func(f *changeset.FileChange) *changeset.FileChange {
			g := *f
			g.New.Data = []byte(strings.Replace(string(f.New.Data), "return 2", "return 3", 1))
			return &g
		}},
		{"base edited", func(f *changeset.FileChange) *changeset.FileChange {
			g := *f
			g.Old.Data = []byte(strings.Replace(string(f.Old.Data), "return 1", "return 7", 1))
			return &g
		}},
		{"status", func(f *changeset.FileChange) *changeset.FileChange {
			g := *f
			g.Status = changeset.Renamed
			return &g
		}},
		{"mode", func(f *changeset.FileChange) *changeset.FileChange {
			g := *f
			g.New.Mode = changeset.ModeSymlink
			return &g
		}},
		{"content kind", func(f *changeset.FileChange) *changeset.FileChange {
			g := *f
			g.Content = changeset.Binary
			g.New.Data = nil
			return &g
		}},
		{"path", func(f *changeset.FileChange) *changeset.FileChange {
			g := *f
			g.NewPath = "z.go"
			return &g
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := &changeset.ChangeSet{Files: []*changeset.FileChange{fileChange(t, "a.go", p1Old, p1New)}}
			an := NewAnalyses()
			split := SplitWith(cs, an)
			kept := an.Analyze // the second user
			f := tc.change(split.Files[0])
			want := analysisSummary(Analyze(f))
			p0 := parses.Load()
			got := kept(f)
			if analysisSummary(got) != want {
				t.Fatalf("stale analysis handed out:\n%s\nwant\n%s", analysisSummary(got), want)
			}
			if _, handed := an.Stats(); handed != 0 {
				t.Fatalf("handed %d for changed inputs", handed)
			}
			if f.Content == changeset.Text && parses.Load() == p0 {
				t.Fatal("not parsed again")
			}
		})
	}
}

// TestParseOnceDone: after Done nothing is kept or handed out.
func TestParseOnceDone(t *testing.T) {
	cs := testSet(t)
	an := NewAnalyses()
	split := SplitWith(cs, an)
	an.Done()
	p0 := parses.Load()
	for _, f := range split.Files {
		an.Analyze(f)
	}
	if parses.Load() == p0 {
		t.Fatal("handed out after Done")
	}
	if _, h := an.Stats(); h != 0 {
		t.Fatalf("handed %d after Done", h)
	}
	SplitWith(cs, an) // keeps nothing now
	if an.m != nil {
		t.Fatal("kept after Done")
	}
	var none *Analyses // nil shares nothing
	if analysisSummary(none.Analyze(cs.Files[0])) != analysisSummary(Analyze(cs.Files[0])) {
		t.Fatal("nil Analyses")
	}
	none.Done()
}

// TestParseOnceTwoLoads: two loads overlapping, each with its own
// Analyses, over versions of the same file: each gets its own version.
func TestParseOnceTwoLoads(t *testing.T) {
	var wg sync.WaitGroup
	for k := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			src := strings.Replace(p1New, "return 2", fmt.Sprintf("return %d", 100+k), 1)
			cs := &changeset.ChangeSet{Files: []*changeset.FileChange{fileChange(t, "a.go", p1Old, src)}}
			an := NewAnalyses()
			split := SplitWith(cs, an)
			a := an.Analyze(split.Files[0])
			an.Done()
			if a == nil || a.New == nil || string(a.New.Src) != src {
				t.Errorf("load %d got another load's analysis", k)
			}
		}()
	}
	wg.Wait()
}

// TestParseOnceBigGenerated: a generated file of 100k lines is parsed
// once per side and handed out whole.
func TestParseOnceBigGenerated(t *testing.T) {
	var b strings.Builder
	b.WriteString("// Code generated by gen. DO NOT EDIT.\n\npackage p\n\n")
	for i := range 25000 {
		fmt.Fprintf(&b, "func F%d() int {\n\treturn %d\n}\n\n", i, i)
	}
	old := b.String()
	nw := strings.Replace(old, "return 777\n", "return 778\n", 1)
	cs := &changeset.ChangeSet{Files: []*changeset.FileChange{fileChange(t, "gen.pb.go", old, nw)}}
	an := NewAnalyses()
	p0 := parses.Load()
	split := SplitWith(cs, an)
	a := an.Analyze(split.Files[0])
	if n := parses.Load() - p0; n != 2 {
		t.Fatalf("parsed %d sides, want 2", n)
	}
	if !a.Generated || a.Problem != "" || len(a.New.Decls) != 25001 {
		t.Fatalf("generated=%v problem=%q decls=%d", a.Generated, a.Problem, len(a.New.Decls))
	}
}
