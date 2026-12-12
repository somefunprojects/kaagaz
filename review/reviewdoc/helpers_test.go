package reviewdoc

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

func seeds() int {
	if n, err := strconv.Atoi(os.Getenv("KAAGAZ_SEEDS")); err == nil && n > 0 {
		return n
	}
	return 40
}

// tree is a model working tree: path to bytes. A file whose bytes hold a
// NUL is binary.
type tree map[string][]byte

func (t tree) clone() tree {
	out := tree{}
	for k, v := range t {
		out[k] = slices.Clone(v)
	}
	return out
}

func isBinary(b []byte) bool { return bytes.IndexByte(b, 0) >= 0 }

// synth builds the change set from base to target without git: the kinds a
// loader would produce for text edits, additions, deletions and binary
// replacements. baseID names the base tree.
func synth(t testing.TB, baseID string, base, target tree) *changeset.ChangeSet {
	t.Helper()
	paths := map[string]bool{}
	for p := range base {
		paths[p] = true
	}
	for p := range target {
		paths[p] = true
	}
	var sorted []string
	for p := range paths {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	cs := &changeset.ChangeSet{Base: changeset.Rev{Spec: baseID, ID: baseID, Tree: baseID}}
	hunks := func(p string, o, n []byte) []changeset.Change {
		r, err := diffcore.Diff(context.Background(), bytetext.New(o), bytetext.New(n), diffcore.Options{})
		if err != nil {
			t.Fatal(err)
		}
		var out []changeset.Change
		for _, h := range r.Hunks {
			out = append(out, changeset.Change{Kind: changeset.KindHunk, Path: p, Hunks: []diffcore.Hunk{h}})
		}
		return out
	}
	for _, p := range sorted {
		o, inBase := base[p]
		n, inTarget := target[p]
		if inBase && inTarget && bytes.Equal(o, n) {
			continue
		}
		f := &changeset.FileChange{Content: changeset.Text}
		switch {
		case !inBase:
			f.Status, f.NewPath = changeset.Added, p
			f.New = changeset.Entry{Mode: changeset.ModeFile, Data: n}
			if isBinary(n) {
				f.Content = changeset.Binary
				f.Changes = []changeset.Change{{Kind: changeset.KindAdd, Path: p, NewMode: changeset.ModeFile, New: n, Content: changeset.Binary}}
			} else {
				f.Changes = append([]changeset.Change{{Kind: changeset.KindAdd, Path: p, NewMode: changeset.ModeFile, Content: changeset.Text}}, hunks(p, nil, n)...)
			}
		case !inTarget:
			f.Status, f.OldPath = changeset.Deleted, p
			f.Old = changeset.Entry{Mode: changeset.ModeFile, Data: o}
			if isBinary(o) {
				f.Content = changeset.Binary
				f.Changes = []changeset.Change{{Kind: changeset.KindDelete, Path: p, OldMode: changeset.ModeFile, Old: o, Content: changeset.Binary}}
			} else {
				f.Changes = append([]changeset.Change{{Kind: changeset.KindDelete, Path: p, OldMode: changeset.ModeFile, Content: changeset.Text}}, hunks(p, o, nil)...)
			}
		default:
			f.Status, f.OldPath, f.NewPath = changeset.Modified, p, p
			f.Old = changeset.Entry{Mode: changeset.ModeFile, Data: o}
			f.New = changeset.Entry{Mode: changeset.ModeFile, Data: n}
			if isBinary(o) || isBinary(n) {
				f.Content = changeset.Binary
				f.Changes = []changeset.Change{{Kind: changeset.KindReplace, Path: p, Old: o, New: n, Content: changeset.Binary}}
			} else {
				f.Changes = hunks(p, o, n)
			}
		}
		cs.Files = append(cs.Files, f)
	}
	return cs
}

func build(t testing.TB, cs *changeset.ChangeSet) *ledger.Ledger {
	t.Helper()
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// shownKey serializes everything an item's ContentID is meant to cover,
// without using hashContent: the model tests compare what was marked with
// what is reviewed by this key.
func shownKey(scope string, it *Item) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q %q %q\n", scope, it.OldPath, it.NewPath)
	for _, e := range it.Excerpts {
		fmt.Fprintf(&b, "%d %q %q %d %d %d %q %q %q %q\n", e.Kind, e.Path, e.From, e.OldMode, e.NewMode,
			e.Content, e.Detail, e.Rule, e.OldOID, e.NewOID)
		for _, p := range e.Parts {
			fmt.Fprintf(&b, " %v %d %d %q %q\n", p.Lines, p.BaseOff, p.BaseLine, p.Old, p.New)
		}
	}
	return b.String()
}

var words = []string{"alpha", "beta", "gamma", "delta", "err != nil", "return x", "}", "{", "x := 1",
	"go func() {", "// TODO fix", "t.Skip()", "os.RemoveAll(dir)", "", "\tindented", "password := \"\""}

func randText(r *rand.Rand) []byte {
	var b bytes.Buffer
	for range 1 + r.IntN(30) {
		b.WriteString(words[r.IntN(len(words))])
		switch r.IntN(12) {
		case 0:
			b.WriteString("\r\n")
		default:
			b.WriteString("\n")
		}
	}
	if r.IntN(8) == 0 {
		b.Truncate(b.Len() - 1) // no final newline
	}
	if r.IntN(15) == 0 {
		b.Write([]byte{0xff, 0xfe, '\n'}) // invalid UTF-8
	}
	return b.Bytes()
}

var somePaths = []string{"a.go", "a_test.go", "pkg/b.go", "pkg/b_test.go", "go.mod", "README.md", "docs/x.md",
	".github/workflows/ci.yml", "img/logo.png", "pkg/deep/c.go", "db/migrations/1.sql", "Makefile"}

func randTree(r *rand.Rand) tree {
	t := tree{}
	for _, p := range somePaths {
		if r.IntN(3) == 0 {
			continue
		}
		if strings.HasSuffix(p, ".png") {
			t[p] = []byte{0, 1, 2, byte(r.IntN(256))}
		} else {
			t[p] = randText(r)
		}
	}
	return t
}

// mutate changes a few files of t in place.
func mutate(r *rand.Rand, t tree) {
	for range 1 + r.IntN(3) {
		p := somePaths[r.IntN(len(somePaths))]
		cur, ok := t[p]
		switch {
		case !ok:
			if strings.HasSuffix(p, ".png") {
				t[p] = []byte{0, byte(r.IntN(256))}
			} else {
				t[p] = randText(r)
			}
		case r.IntN(6) == 0:
			delete(t, p)
		case isBinary(cur):
			t[p] = []byte{0, byte(r.IntN(256)), byte(r.IntN(256))}
		default:
			lines := bytes.SplitAfter(cur, []byte("\n"))
			i := r.IntN(len(lines))
			switch r.IntN(3) {
			case 0:
				lines[i] = []byte(words[r.IntN(len(words))] + "\n")
			case 1:
				lines = slices.Insert(lines, i, []byte(words[r.IntN(len(words))]+"\n"))
			default:
				lines = slices.Delete(lines, i, i+1)
			}
			t[p] = bytes.Join(lines, nil)
		}
	}
}

func rowsText(d *Doc) string {
	var b strings.Builder
	for _, r := range d.Rows {
		b.WriteString(Text(RowLines(r)))
	}
	return b.String()
}

func byPath(t testing.TB, d *Doc, path string) *Item {
	t.Helper()
	for _, it := range d.Items {
		if it.NewPath == path || it.OldPath == path {
			return it
		}
	}
	t.Fatalf("no item at %s", path)
	return nil
}
