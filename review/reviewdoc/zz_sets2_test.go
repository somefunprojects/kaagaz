package reviewdoc

// Fix round of the per-side index (review of 737a7cb9): linkTask now finds
// the declaration an item uses by index, not by walking every named
// declaration per item. Held to the code before, kept verbatim as the
// oracle, on random items: same-named declarations in several
// directories, packages named like their directory or not, "" and "_"
// names, methods, non-ASCII names, and a task naming declarations that do
// not exist.

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// oracleLinkTask is linkTask at 737a7cb9.
func oracleLinkTask(items []*Item, fs []*facts, words map[string]bool) {
	links := make([]*TaskLink, len(items))
	type named struct {
		item int
		name string
	}
	var decls []named // declarations the text names, in item and key order
	for i, x := range fs {
		if w := firstWord(words, x.names...); w != "" {
			links[i] = &TaskLink{Word: w}
		}
		for _, k := range x.unit.Decls {
			// A method's key ("func (T) M") declares no bare name here:
			// declNamesOfKey gives none that an identifier can equal.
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
	for i, x := range fs {
		if links[i] != nil {
			continue
		}
		for _, d := range decls {
			from := fs[d.item]
			used := x.dir == from.dir && x.bare[d.name]
			if x.dir != from.dir {
				for _, p := range from.pkgs {
					used = used || p != "" && x.qual[p+"."+d.name]
				}
			}
			if used && links[d.item] != nil && links[d.item].Hops == 0 {
				links[i] = &TaskLink{Via: d.name, From: items[d.item].Content, Hops: 1}
				break
			}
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

func TestLinkTaskMatchesOldCode(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	names := []string{"Load", "load", "Ünï", "Ä", "Save", "_", "Ghost", "x", "Run"}
	dirs := []string{"a", "b", "c/ü", "."}
	pkgNames := []string{"a", "b", "ü", "", "main"}
	key := func() string {
		n := names[r.IntN(len(names))]
		switch r.IntN(6) {
		case 0:
			return "func (T) " + n
		case 1:
			return "var " + n + "," + names[r.IntN(len(names))]
		case 2:
			return "type " + n
		case 3:
			return "func " + n + "#2"
		case 4:
			return "import"
		}
		return "func " + n
	}
	hops := 0
	for trial := range 500 {
		n := 1 + r.IntN(25)
		items := make([]*Item, n)
		fs := make([]*facts, n)
		for i := range items {
			var c ContentID
			c[0], c[1] = byte(trial), byte(i)
			items[i] = &Item{Content: c, Header: Header{Title: fmt.Sprintf("item %d", i)}}
			dir := dirs[r.IntN(len(dirs))]
			x := &facts{dir: dir, pkgs: []string{pkgNames[r.IntN(len(pkgNames))], dir}, bare: map[string]bool{}, qual: map[string]bool{}}
			for range r.IntN(4) {
				x.unit.Decls = append(x.unit.Decls, key())
			}
			for range r.IntN(6) {
				x.bare[names[r.IntN(len(names))]] = true
			}
			for range r.IntN(6) {
				x.qual[pkgNames[r.IntN(len(pkgNames))]+"."+names[r.IntN(len(names))]] = true
			}
			if r.IntN(4) == 0 {
				x.names = []string{fmt.Sprintf("file%d.go", i)}
			}
			x.names = append(x.names, qualifiedNames(x.unit.Decls, x.pkgs...)...)
			for _, k := range x.unit.Decls {
				x.names = append(x.names, declNamesOfKey(k)...)
			}
			fs[i] = x
		}
		words := map[string]bool{"Ghost": true, "Missing": true, "b.Nothing": true}
		for range r.IntN(5) {
			switch r.IntN(3) {
			case 0:
				words[names[r.IntN(len(names))]] = true
			case 1:
				words[pkgNames[r.IntN(len(pkgNames))]+"."+names[r.IntN(len(names))]] = true
			default:
				words[fmt.Sprintf("file%d.go", r.IntN(n))] = true
			}
		}
		clone := func() ([]*Item, []*facts) {
			ci, cf := make([]*Item, n), make([]*facts, n)
			for i := range items {
				it := *items[i]
				ci[i] = &it
				x := *fs[i]
				x.extra = slices.Clone(x.extra)
				cf[i] = &x
			}
			return ci, cf
		}
		gi, gf := clone()
		wi, wf := clone()
		linkTask(gi, gf, words)
		oracleLinkTask(wi, wf, words)
		for i := range gi {
			if gi[i].Task != nil && gi[i].Task.Hops == 1 {
				hops++
			}
			if !reflect.DeepEqual(gi[i].Task, wi[i].Task) || !reflect.DeepEqual(gf[i].extra, wf[i].extra) {
				t.Fatalf("trial %d item %d: link %+v %+v, old code %+v %+v", trial, i, gi[i].Task, gf[i].extra, wi[i].Task, wf[i].extra)
			}
		}
	}
	if hops < 100 {
		t.Errorf("only %d items linked by use: the trials do not test the index", hops)
	}
	_ = strings.Cut
	_ = gounits.IsGo
}
