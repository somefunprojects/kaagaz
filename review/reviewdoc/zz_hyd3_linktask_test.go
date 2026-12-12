package reviewdoc

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// zzHyd3OldLinkTask is the oracle from 2da1b4b5:review/reviewdoc/careless.go.
func zzHyd3OldLinkTask(items []*Item, fs []*facts, words map[string]bool) {
	links := make([]*TaskLink, len(items))
	type named struct {
		item int
		name string
	}
	var decls []named
	for i, x := range fs {
		if w := firstWord(words, x.names...); w != "" {
			links[i] = &TaskLink{Word: w}
		}
		for _, k := range x.unit.Decls {
			quals := qualifiedNames([]string{k}, x.pkgs...)
			for _, n := range declNamesOfKey(k) {
				if n == "" || n == "_" {
					continue
				}
				if words[n] || slices.ContainsFunc(quals, func(q string) bool { return words[q] && strings.HasSuffix(q, "."+n) }) {
					decls = append(decls, named{i, n})
				}
			}
		}
	}
	type cand struct {
		idx int
		dir string
	}
	byBare := map[[2]string]int{}
	byQual := map[string][]cand{}
	for idx, d := range decls {
		if l := links[d.item]; l == nil || l.Hops != 0 {
			continue
		}
		from := fs[d.item]
		if _, ok := byBare[[2]string{from.dir, d.name}]; !ok {
			byBare[[2]string{from.dir, d.name}] = idx
		}
		for _, p := range from.pkgs {
			if p == "" {
				continue
			}
			q := p + "." + d.name
			switch c := byQual[q]; {
			case len(c) == 0:
				byQual[q] = []cand{{idx, from.dir}}
			case len(c) == 1 && c[0].dir != from.dir:
				byQual[q] = append(c, cand{idx, from.dir})
			}
		}
	}
	for i, x := range fs {
		if links[i] != nil {
			continue
		}
		best := -1
		for n := range x.bare {
			if idx, ok := byBare[[2]string{x.dir, n}]; ok && (best < 0 || idx < best) {
				best = idx
			}
		}
		for q := range x.qual {
			for _, c := range byQual[q] {
				if c.dir != x.dir {
					if best < 0 || c.idx < best {
						best = c.idx
					}
					break
				}
			}
		}
		if best >= 0 {
			d := decls[best]
			links[i] = &TaskLink{Via: d.name, From: items[d.item].Content, Hops: 1}
		}
	}
	title := map[ContentID]string{}
	for _, it := range items {
		title[it.Content] = it.Header.Title
	}
	for i, it := range items {
		x := fs[i]
		switch l := links[i]; {
		case l == nil:
			it.Task = &TaskLink{Outside: true}
			x.extra = append(x.extra, Reason{Signal: SignalOutsideTask, Lane: Decisions, Points: 40, About: AboutTask,
				Evidence: "no path or declaration of it is named in the task or summary, nor does it use a declaration that is"})
		case l.Hops == 0:
			it.Task = l
			x.extra = append(x.extra, Reason{Signal: SignalInTask, Evidence: "named: " + clip(l.Word)})
		default:
			it.Task = l
			x.extra = append(x.extra, Reason{Signal: SignalInTask,
				Evidence: fmt.Sprintf("uses %s, which the text names, declared in %s", clip(l.Via), title[l.From])})
		}
	}
}

func zzHyd3CloneInputs(items []*Item, fs []*facts) ([]*Item, []*facts) {
	itemsCopy := make([]*Item, len(items))
	for i, it := range items {
		c := *it
		if it.Task != nil {
			tl := *it.Task
			c.Task = &tl
		}
		itemsCopy[i] = &c
	}
	fsCopy := make([]*facts, len(fs))
	for i, f := range fs {
		c := *f
		c.names = slices.Clone(f.names)
		c.pkgs = slices.Clone(f.pkgs)
		c.extra = slices.Clone(f.extra)
		c.unit.Decls = slices.Clone(f.unit.Decls)
		c.unit.Names = slices.Clone(f.unit.Names)
		fsCopy[i] = &c
	}
	return itemsCopy, fsCopy
}

func zzHyd3AssertEquivalent(t *testing.T, name string, items []*Item, fs []*facts, words map[string]bool) {
	t.Helper()
	gotItems, gotFS := zzHyd3CloneInputs(items, fs)
	wantItems, wantFS := zzHyd3CloneInputs(items, fs)

	linkTask(gotItems, gotFS, words)
	zzHyd3OldLinkTask(wantItems, wantFS, words)

	for i := range items {
		if !reflect.DeepEqual(gotItems[i].Task, wantItems[i].Task) {
			t.Errorf("%s: item[%d].Task = %+v, want %+v", name, i, gotItems[i].Task, wantItems[i].Task)
		}
		if !reflect.DeepEqual(gotFS[i].extra, wantFS[i].extra) {
			t.Errorf("%s: fs[%d].extra = %+v, want %+v", name, i, gotFS[i].extra, wantFS[i].extra)
		}
	}
}

func zzHyd3ID(b byte) ContentID {
	var id ContentID
	id[0] = b
	return id
}

func TestZZHyd3LinkTaskMatchesOracle(t *testing.T) {
	type tc struct {
		name  string
		items []*Item
		fs    []*facts
		words map[string]bool
	}
	cases := []tc{
		{
			name: "multi_dot_pkg_T_M_and_a_b_c",
			items: []*Item{
				{Content: zzHyd3ID(1), Header: Header{Title: "a.go"}},
				{Content: zzHyd3ID(2), Header: Header{Title: "b.go"}},
			},
			fs: []*facts{
				{
					dir:   "a/b",
					pkgs:  []string{"a.b", "b"},
					names: []string{"a.b.c", "pkg.T.M"},
					unit:  gounits.Unit{Decls: []string{"func (T) M", "func c", "type a.b.c"}},
				},
				{
					dir:  "other",
					pkgs: []string{"other"},
					bare: map[string]bool{"M": true, "c": true, "a.b.c": true},
					qual: map[string]bool{"a.b.c": true, "b.c": true, "pkg.T.M": true},
				},
			},
			words: map[string]bool{"pkg.T.M": true, "a.b.c": true},
		},
		{
			name: "suffix_collisions_Foo_xFoo_T_T1",
			items: []*Item{
				{Content: zzHyd3ID(1), Header: Header{Title: "decl.go"}},
				{Content: zzHyd3ID(2), Header: Header{Title: "use_foo.go"}},
				{Content: zzHyd3ID(3), Header: Header{Title: "use_t.go"}},
			},
			fs: []*facts{
				{
					dir:   "p",
					pkgs:  []string{"p"},
					names: []string{"p.xFoo", "p.T1"},
					unit:  gounits.Unit{Decls: []string{"func Foo", "func xFoo", "type T,T1"}},
				},
				{
					dir:  "p",
					pkgs: []string{"p"},
					bare: map[string]bool{"Foo": true, "T": true},
				},
				{
					dir:  "q",
					pkgs: []string{"q"},
					qual: map[string]bool{"p.Foo": true, "p.xFoo": true, "p.T": true, "p.T1": true},
				},
			},
			words: map[string]bool{"p.xFoo": true, "p.T1": true},
		},
		{
			name: "names_with_dots_empty_and_underscore",
			items: []*Item{
				{Content: zzHyd3ID(1), Header: Header{Title: "weird.go"}},
				{Content: zzHyd3ID(2), Header: Header{Title: "caller.go"}},
			},
			fs: []*facts{
				{
					dir:   "d",
					pkgs:  []string{"d", "", ".", "/"},
					names: []string{"d.a.b"},
					unit:  gounits.Unit{Decls: []string{"func ", "func _", "func a.b", "type ,_,a.b,"}},
				},
				{
					dir:  "d",
					pkgs: []string{"d"},
					bare: map[string]bool{"": true, "_": true, "a.b": true},
				},
			},
			words: map[string]bool{"d.a.b": true, "d.": true, "d._": true, ".": true},
		},
		{
			name: "repeating_names_in_keys_and_decls",
			items: []*Item{
				{Content: zzHyd3ID(1), Header: Header{Title: "dup.go"}},
				{Content: zzHyd3ID(2), Header: Header{Title: "use.go"}},
			},
			fs: []*facts{
				{
					dir:   "p",
					pkgs:  []string{"p", "p"},
					names: []string{"p.Alpha"},
					unit:  gounits.Unit{Decls: []string{"type Alpha,Alpha,Beta", "type Alpha,Gamma", "func Beta"}},
				},
				{
					dir:  "p",
					pkgs: []string{"p"},
					bare: map[string]bool{"Alpha": true, "Beta": true},
				},
			},
			words: map[string]bool{"p.Alpha": true, "p.Beta": true},
		},
		{
			name: "methods_qualified_by_receiver_vs_package",
			items: []*Item{
				{Content: zzHyd3ID(1), Header: Header{Title: "m.go"}},
				{Content: zzHyd3ID(2), Header: Header{Title: "u1.go"}},
				{Content: zzHyd3ID(3), Header: Header{Title: "u2.go"}},
			},
			fs: []*facts{
				{
					dir:   "pkg",
					pkgs:  []string{"pkg"},
					names: []string{"T.M", "pkg.T.M", "pkg.M"},
					unit:  gounits.Unit{Decls: []string{"func (T) M"}},
				},
				{
					dir:  "pkg",
					pkgs: []string{"pkg"},
					bare: map[string]bool{"M": true},
				},
				{
					dir:  "other",
					pkgs: []string{"other"},
					qual: map[string]bool{"T.M": true, "pkg.M": true},
				},
			},
			words: map[string]bool{"T.M": true, "pkg.T.M": true, "pkg.M": true},
		},
		{
			name: "text_mentions_only_pkg_or_only_name",
			items: []*Item{
				{Content: zzHyd3ID(1), Header: Header{Title: "a.go"}},
				{Content: zzHyd3ID(2), Header: Header{Title: "b.go"}},
			},
			fs: []*facts{
				{
					dir:   "alpha",
					pkgs:  []string{"alpha"},
					names: []string{"alpha.Run"},
					unit:  gounits.Unit{Decls: []string{"func Run"}},
				},
				{
					dir:  "beta",
					pkgs: []string{"beta"},
					qual: map[string]bool{"alpha.Run": true},
				},
			},
			words: map[string]bool{"alpha": true},
		},
		{
			name: "non_ascii_and_invalid_utf8",
			items: []*Item{
				{Content: zzHyd3ID(1), Header: Header{Title: "uni.go"}},
				{Content: zzHyd3ID(2), Header: Header{Title: "call.go"}},
			},
			fs: []*facts{
				{
					dir:   "π",
					pkgs:  []string{"π", "π.Φ"},
					names: []string{"π.Φ.μ", "π.α"},
					unit:  gounits.Unit{Decls: []string{"func α", "func μ", "func \xff\xfe"}},
				},
				{
					dir:  "π",
					pkgs: []string{"π"},
					bare: map[string]bool{"α": true, "μ": true, "\xff\xfe": true},
				},
			},
			words: map[string]bool{"π.Φ.μ": true, "π.α": true, "π.\xff\xfe": true},
		},
		{
			name: "type_group_many_names",
			items: []*Item{
				{Content: zzHyd3ID(1), Header: Header{Title: "types.go"}},
				{Content: zzHyd3ID(2), Header: Header{Title: "use_b.go"}},
				{Content: zzHyd3ID(3), Header: Header{Title: "use_c.go"}},
			},
			fs: []*facts{
				{
					dir:   "model",
					pkgs:  []string{"model"},
					names: []string{"model.A", "model.B", "model.C"},
					unit:  gounits.Unit{Decls: []string{"type A,B,C"}},
				},
				{
					dir:  "model",
					pkgs: []string{"model"},
					bare: map[string]bool{"B": true},
				},
				{
					dir:  "api",
					pkgs: []string{"api"},
					qual: map[string]bool{"model.C": true},
				},
			},
			words: map[string]bool{"model.B": true, "model.C": true},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			zzHyd3AssertEquivalent(t, c.name, c.items, c.fs, c.words)
		})
	}
}

func TestZZHyd3TypeGroupAndGeneratedEndToEnd(t *testing.T) {
	base := tree{
		"model/types.go": []byte("package model\n\ntype (\n\tAlpha int\n\tBeta  string\n\tGamma bool\n)\n"),
		"model/gen.go":   []byte("// Code generated by stringer DO NOT EDIT.\npackage model\n\nfunc (Alpha) String() string { return \"\" }\n"),
		"app/main.go":    []byte("package app\n\nimport \"model\"\n\nvar _ model.Beta\n"),
	}
	target := tree{
		"model/types.go": []byte("package model\n\ntype (\n\tAlpha int64\n\tBeta  string\n\tGamma bool\n)\n"),
		"model/gen.go":   []byte("// Code generated by stringer DO NOT EDIT.\npackage model\n\nfunc (Alpha) String() string { return \"alpha\" }\n"),
		"app/main.go":    []byte("package app\n\nimport \"model\"\n\nvar _ model.Beta = \"x\"\n"),
	}
	cs := synth(t, "base1", base, target)
	d, err := Build(build(t, gounits.Split(cs)), nil, Options{Task: "Update model.Beta and model.Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Covered(); err != nil {
		t.Fatalf("not proved: %v", err)
	}
	itTypes := find(t, d, "model/types.go", "Alpha int64")
	if itTypes.Task == nil || itTypes.Task.Outside {
		t.Errorf("model/types.go should be in task: %+v", itTypes.Task)
	}
	itApp := find(t, d, "app/main.go", "model.Beta")
	if itApp.Task == nil || itApp.Task.Outside || itApp.Task.Hops != 1 || itApp.Task.Via != "Beta" {
		t.Errorf("app/main.go should link via Beta (Hops 1): %+v", itApp.Task)
	}
	itGen := find(t, d, "model/gen.go", "return \"alpha\"")
	if itGen.Task == nil || itGen.Task.Outside || itGen.Task.Hops != 1 || itGen.Task.Via != "Alpha" || !hasSignal(itGen, SignalGenerated) {
		t.Errorf("model/gen.go should link via Alpha and be marked generated: task=%+v reasons=%v", itGen.Task, itGen.Reasons)
	}
}

func TestZZHyd3LinkTaskFuzzOracle(t *testing.T) {
	vocab := []string{"", "_", ".", "T", "T1", "Foo", "xFoo", "a.b", "a.b.c", "pkg", "v1.pkg", "M", "α", "π.Φ", "μ"}
	rng := rand.New(rand.NewPCG(20261126, 1013))
	iters := seeds() * 10
	for s := range iters {
		nItems := 1 + rng.IntN(5)
		items := make([]*Item, nItems)
		fs := make([]*facts, nItems)
		for i := range nItems {
			items[i] = &Item{
				Content: zzHyd3ID(byte(i + 1)),
				Header:  Header{Title: fmt.Sprintf("f%d.go", i)},
			}
			nPkgs := rng.IntN(4)
			pkgs := make([]string, nPkgs)
			for j := range nPkgs {
				pkgs[j] = vocab[rng.IntN(len(vocab))]
			}
			nDecls := rng.IntN(5)
			decls := make([]string, nDecls)
			for j := range nDecls {
				switch rng.IntN(4) {
				case 0:
					decls[j] = "func " + vocab[rng.IntN(len(vocab))]
				case 1:
					decls[j] = "func (" + vocab[rng.IntN(len(vocab))] + ") " + vocab[rng.IntN(len(vocab))]
				case 2:
					parts := make([]string, 1+rng.IntN(4))
					for k := range parts {
						parts[k] = vocab[rng.IntN(len(vocab))]
					}
					decls[j] = "type " + strings.Join(parts, ",")
				default:
					decls[j] = "var " + vocab[rng.IntN(len(vocab))]
				}
			}
			names := make([]string, 0, 4)
			for range rng.IntN(4) {
				names = append(names, vocab[rng.IntN(len(vocab))])
			}
			names = append(names, qualifiedNames(decls, pkgs...)...)
			bare := map[string]bool{}
			qual := map[string]bool{}
			for range rng.IntN(5) {
				bare[vocab[rng.IntN(len(vocab))]] = true
				qual[vocab[rng.IntN(len(vocab))]+"."+vocab[rng.IntN(len(vocab))]] = true
			}
			fs[i] = &facts{
				dir:   vocab[rng.IntN(len(vocab))],
				pkgs:  pkgs,
				names: names,
				bare:  bare,
				qual:  qual,
				unit:  gounits.Unit{Decls: decls},
			}
		}
		words := map[string]bool{}
		for range rng.IntN(10) {
			w := vocab[rng.IntN(len(vocab))]
			if rng.IntN(2) == 0 {
				w += "." + vocab[rng.IntN(len(vocab))]
			}
			if rng.IntN(3) == 0 {
				w += "." + vocab[rng.IntN(len(vocab))]
			}
			words[w] = true
		}
		zzHyd3AssertEquivalent(t, fmt.Sprintf("seed_%d", s), items, fs, words)
	}
}
