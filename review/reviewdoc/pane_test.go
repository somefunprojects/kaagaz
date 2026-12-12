package reviewdoc

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/claim"
)

func claimShort(d *Doc) string {
	return claim.Short(claim.Of(d.Ledger.ChangeSet), func(s string) string { return s })
}

// Tests of what the review pane (ui/reviewcomp) reads from a document: the
// target offsets of parts and lines, the tab-exact flag, receipts of the
// bytes shown, and the base file of an item.

func mustDoc(t *testing.T, base, target tree, o Options) *Doc {
	t.Helper()
	d, err := Build(build(t, synth(t, "base1", base, target)), nil, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Covered(); err != nil {
		t.Fatalf("not proved: %v", err)
	}
	return d
}

func TestTargetOffsetsLandInTheTarget(t *testing.T) {
	for seed := range uint64(seeds()) {
		r := rand.New(rand.NewPCG(seed, 31))
		base := randTree(r)
		target := base.clone()
		mutate(r, target)
		d := mustDoc(t, base, target, Options{})
		for _, it := range d.Items {
			for ei, e := range it.Excerpts {
				for pi, pt := range e.Parts {
					if !pt.Lines {
						if pt.TargetOff != 0 || pt.TargetLine != 0 {
							t.Fatalf("seed %d: a whole-content part has target %d/%d", seed, pt.TargetOff, pt.TargetLine)
						}
						continue
					}
					tf := target[it.NewPath]
					if pt.TargetOff+len(pt.New) > len(tf) || !bytes.Equal(tf[pt.TargetOff:pt.TargetOff+len(pt.New)], pt.New) {
						t.Fatalf("seed %d: %s part %d/%d: the new bytes are not at target byte %d", seed, it.NewPath, ei, pi, pt.TargetOff)
					}
					if n := bytes.Count(tf[:pt.TargetOff], []byte("\n")); n != pt.TargetLine {
						t.Fatalf("seed %d: %s: target line %d, want %d", seed, it.NewPath, pt.TargetLine, n)
					}
				}
			}
			for _, l := range it.Lines() {
				switch {
				case l.Kind == LineNew && it.Excerpts[l.Excerpt].Parts[l.Part].Lines:
					pt := it.Excerpts[l.Excerpt].Parts[l.Part]
					tf := target[it.NewPath]
					if l.TargetOff < 0 || l.TargetOff+l.Len > len(tf) || !bytes.Equal(tf[l.TargetOff:l.TargetOff+l.Len], pt.New[l.Off:l.Off+l.Len]) {
						t.Fatalf("seed %d: %s: line %q has target offset %d", seed, it.NewPath, l.Text, l.TargetOff)
					}
				case l.TargetOff != -1:
					t.Fatalf("seed %d: a %v line has target offset %d", seed, l.Kind, l.TargetOff)
				}
			}
		}
	}
}

// TestTabsStayBytes: a tab inside a line is the file's byte in the review
// data, so a line whose only blanks are such tabs is Exact (ruling B-d:
// drawers mark tabs); a tab or space ending a line is escaped.
func TestTabsStayBytes(t *testing.T) {
	cases := []struct {
		line  string
		exact bool
		name  string
	}{
		{"a\tb\n", true, "inner tab"},
		{"\tx := 1\n", true, "indent"},
		{"\tx\t\n", false, "indent and trailing tab"},
		{"\ta\\b\n", false, "tab and backslash"},
		{"a\t\n", false, "trailing tab"},
		{"\t\t\n", false, "only tabs"},
		{"a \n", false, "trailing space"},
		{"a\t \t\n", false, "trailing tab and space"},
		{"a \t\n", false, "space then tab"},
		{"a\\t\n", false, "backslash t"},
		{"a\\\t\n", false, "backslash then tab"},
		{"x\r\n", false, "CR LF"},
		{"\u200bq\t\n", false, "hidden character"},
		{"plain\n", true, "plain"},
	}
	for _, c := range cases {
		// The line under test is the only new line, between two kept ones.
		base := tree{"f.txt": []byte("top\nold\nbottom\n")}
		target := tree{"f.txt": []byte("top\n" + c.line + "bottom\n")}
		d := mustDoc(t, base, target, Options{})
		found := false
		for _, l := range d.Items[0].Lines() {
			if l.Kind != LineNew {
				continue
			}
			found = true
			if l.Exact != c.exact {
				t.Errorf("%s: %q shown %q: Exact %v, want %v", c.name, c.line, l.Text, l.Exact, c.exact)
			}
		}
		if !found {
			t.Fatalf("%s: no new line", c.name)
		}
	}
	// A last line without a line break is never Exact.
	d := mustDoc(t, tree{"f.txt": []byte("a\n")}, tree{"f.txt": []byte("a\nb\t")}, Options{})
	for _, l := range d.Items[0].Lines() {
		if l.Kind == LineNew && l.Exact {
			t.Fatalf("%q is Exact", l.Text)
		}
	}
}

// TestExactMeansTheBytes: wherever Exact is set, the line is the source
// line, over random documents.
func TestExactMeansTheBytes(t *testing.T) {
	for seed := range uint64(seeds()) {
		r := rand.New(rand.NewPCG(seed, 37))
		base := randTree(r)
		target := base.clone()
		mutate(r, target)
		d := mustDoc(t, base, target, Options{})
		for _, it := range d.Items {
			for _, l := range it.Lines() {
				if l.Kind != LineOld && l.Kind != LineNew {
					continue
				}
				pt := it.Excerpts[l.Excerpt].Parts[l.Part]
				src := pt.New
				if l.Kind == LineOld {
					src = pt.Old
				}
				line := string(src[l.Off : l.Off+l.Len])
				if l.Exact && l.Text[l.Prefix:]+"\n" != line {
					t.Fatalf("seed %d: %q is exact but shows %q", seed, l.Text, line)
				}
			}
		}
	}
}

// R115 restated (was TestMarkShownCollapsedAndUnknown: the receipt is gone,
// the promise is Mark's): a collapsed item and an unknown content id are
// not marked.
func TestMarkShownCollapsedAndUnknown(t *testing.T) {
	base := tree{"a.txt": []byte("a\n"), "b.txt": []byte("b\n")}
	target := tree{"a.txt": []byte("A\n"), "b.txt": []byte("B\n")}
	l := build(t, synth(t, "base1", base, target))
	s, err := Open(NewMemStore(), l, Options{})
	if err != nil {
		t.Fatal(err)
	}
	a := s.Doc().Items[0]
	if err := s.SetOptions(Options{Collapse: func(it *Item) bool { return it.Content == a.Content }}); err != nil {
		t.Fatal(err)
	}
	if err := s.Mark(a.Content); !errors.Is(err, ErrNotShown) {
		t.Fatalf("a collapsed item was marked: %v", err)
	}
	c := a.Content
	c[0] ^= 1
	if err := s.Mark(c); !errors.Is(err, ErrNotShown) {
		t.Fatalf("an unknown content id: %v", err)
	}
}

func TestBaseFile(t *testing.T) {
	base := tree{"m.txt": []byte("one\ntwo\n"), "gone.txt": []byte("x\n")}
	target := tree{"m.txt": []byte("one\n2\n"), "new.txt": []byte("y\n")}
	d := mustDoc(t, base, target, Options{})
	for _, it := range d.Items {
		p, text, ok := it.BaseFile()
		switch it.Header.Title {
		case "m.txt", "gone.txt":
			if !ok || p != it.OldPath || !bytes.Equal(text, base[p]) {
				t.Fatalf("%s: BaseFile %q %q %v", it.Header.Title, p, text, ok)
			}
			for _, e := range it.Excerpts {
				for _, pt := range e.Parts {
					if pt.Lines && !bytes.Equal(text[pt.BaseOff:pt.BaseOff+len(pt.Old)], pt.Old) {
						t.Fatalf("%s: removed lines not at their base offset", p)
					}
				}
			}
		case "new.txt":
			if ok {
				t.Fatal("an added file has a base file")
			}
		}
	}
}

func TestBaseLabel(t *testing.T) {
	d := mustDoc(t, tree{"a": []byte("1\n")}, tree{"a": []byte("2\n")}, Options{})
	if got := d.BaseLabel(); got == "" {
		t.Fatalf("label %q", got)
	}
	short := claimShort(d)
	if !strings.HasPrefix(short, "base "+d.BaseLabel()+" · ") {
		t.Fatalf("the label %q is not how the claim names the base: %q", d.BaseLabel(), short)
	}
}
