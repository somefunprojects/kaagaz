package reviewdoc

// Second review of the fix round 4f920eec (sets and indexes): linkTask by
// index, held to f2bd853e's linkTask (copied below, verbatim) on inputs
// made to collide: few directories and package names, the same package
// name in several directories, one directory read under several package
// names, x_test packages, "", ".", "/", duplicated package names in one
// item's list, items in rotated and reversed order. And the one loop left
// in linkTask that grows with the square of a declaration's names.

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"
)

// rev2OracleLinkTask is linkTask at f2bd853e.
func rev2OracleLinkTask(items []*Item, fs []*facts, words map[string]bool) {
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

func rev2RunBoth(t *testing.T, name string, items []*Item, fs []*facts, words map[string]bool) (hops int) {
	t.Helper()
	clone := func() ([]*Item, []*facts) {
		ci, cf := make([]*Item, len(items)), make([]*facts, len(fs))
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
	rev2OracleLinkTask(wi, wf, words)
	for i := range gi {
		if gi[i].Task != nil && gi[i].Task.Hops == 1 {
			hops++
		}
		if !reflect.DeepEqual(gi[i].Task, wi[i].Task) || !reflect.DeepEqual(gf[i].extra, wf[i].extra) {
			t.Fatalf("%s item %d (dir %q pkgs %q): link %+v, f2bd853e %+v", name, i, fs[i].dir, fs[i].pkgs, gi[i].Task, wi[i].Task)
		}
	}
	return hops
}

func TestRev2LinkTaskCollidingPackagesMatchesOld(t *testing.T) {
	r := rand.New(rand.NewPCG(2026, 1126))
	names := []string{"Load", "Save", "x", "Ünï", "_", "init", "T"}
	dirs := []string{"a", "b", "c/a", "a_test", "."}
	pkgNames := []string{"a", "b", "a_test", "", ".", "/", "main", "ü"}
	key := func() string {
		n := names[r.IntN(len(names))]
		switch r.IntN(7) {
		case 0:
			return "func (T) " + n
		case 1:
			return "func (*T[K]) " + n
		case 2:
			return "type " + n + "," + names[r.IntN(len(names))]
		case 3:
			return "var " + n + "," + n
		case 4:
			return "func " + n + "#" + fmt.Sprint(r.IntN(3))
		case 5:
			return "const "
		}
		return "func " + n
	}
	hops := 0
	for trial := range 1500 {
		n := 2 + r.IntN(40)
		items := make([]*Item, n)
		fs := make([]*facts, n)
		for i := range items {
			var c ContentID
			c[0], c[1], c[2] = byte(trial), byte(trial>>8), byte(i)
			items[i] = &Item{Content: c, Header: Header{Title: fmt.Sprintf("item %d", i)}}
			dir := dirs[r.IntN(len(dirs))]
			x := &facts{dir: dir, bare: map[string]bool{}, qual: map[string]bool{}}
			for range 1 + r.IntN(3) {
				x.pkgs = append(x.pkgs, pkgNames[r.IntN(len(pkgNames))])
			}
			if r.IntN(2) == 0 {
				x.pkgs = append(x.pkgs, dir, dir) // the directory's name, twice
			}
			for range r.IntN(4) {
				x.unit.Decls = append(x.unit.Decls, key())
			}
			for range r.IntN(5) {
				x.bare[names[r.IntN(len(names))]] = true
			}
			for range r.IntN(5) {
				x.qual[pkgNames[r.IntN(len(pkgNames))]+"."+names[r.IntN(len(names))]] = true
			}
			if r.IntN(5) == 0 {
				x.names = []string{fmt.Sprintf("f%d.go", i)}
			}
			x.names = append(x.names, qualifiedNames(x.unit.Decls, x.pkgs...)...)
			for _, k := range x.unit.Decls {
				x.names = append(x.names, declNamesOfKey(k)...)
			}
			fs[i] = x
		}
		words := map[string]bool{}
		for range 1 + r.IntN(4) {
			switch r.IntN(3) {
			case 0:
				words[names[r.IntN(len(names))]] = true
			case 1:
				words[pkgNames[r.IntN(len(pkgNames))]+"."+names[r.IntN(len(names))]] = true
			default:
				words[fmt.Sprintf("f%d.go", r.IntN(n))] = true
			}
		}
		hops += rev2RunBoth(t, fmt.Sprintf("trial %d", trial), items, fs, words)
		// The same items rotated and reversed: decl order changes which
		// declaration wins.
		ri, rf := slices.Clone(items), slices.Clone(fs)
		ri, rf = append(ri[1:], ri[0]), append(rf[1:], rf[0])
		rev2RunBoth(t, fmt.Sprintf("trial %d rotated", trial), ri, rf, words)
		slices.Reverse(ri)
		slices.Reverse(rf)
		rev2RunBoth(t, fmt.Sprintf("trial %d reversed", trial), ri, rf, words)
	}
	if hops < 500 {
		t.Errorf("only %d items linked by use: the trials do not reach the index", hops)
	}
}

// TestRev2LinkTaskSamePackageTwoDirs: package "a" declared in directories
// a and c/a, both named by the text as a.Load; an item in a uses a.Load
// (another directory's, qualified) and must link to c/a's, the first in a
// directory other than its own, whatever the order.
func TestRev2LinkTaskSamePackageTwoDirs(t *testing.T) {
	mk := func(dir string, decls []string, qual ...string) *facts {
		x := &facts{dir: dir, pkgs: []string{"a", dir[strings.LastIndex(dir, "/")+1:]}, bare: map[string]bool{}, qual: map[string]bool{}}
		x.unit.Decls = decls
		for _, q := range qual {
			x.qual[q] = true
		}
		x.names = qualifiedNames(decls, x.pkgs...)
		return x
	}
	base := []*facts{
		mk("a", []string{"func Load"}),
		mk("c/a", []string{"func Load"}),
		mk("a", nil, "a.Load"),
		mk("c/a", nil, "a.Load"),
		mk("b", nil, "a.Load"),
	}
	words := map[string]bool{"a.Load": true}
	for rot := range len(base) {
		fs := append(slices.Clone(base[rot:]), base[:rot]...)
		items := make([]*Item, len(fs))
		for i := range items {
			items[i] = &Item{Header: Header{Title: fs[i].dir}}
			items[i].Content[0] = byte(i)
			x := *fs[i]
			fs[i] = &x
		}
		rev2RunBoth(t, fmt.Sprintf("rotation %d", rot), items, fs, words)
		ri, rf := slices.Clone(items), slices.Clone(fs)
		slices.Reverse(ri)
		slices.Reverse(rf)
		rev2RunBoth(t, fmt.Sprintf("rotation %d reversed", rot), ri, rf, words)
	}
}

// TestRev2LinkTaskTypeGroupLinear: one item's unit is a type group of n
// types (one key "type T0,T1,..."), none named by the text. linkTask's
// first loop builds the qualified names of the key (2n) and, for each of
// its n names, scans them all: n² per key. A generated file's type block
// of a few thousand types is a real input. Four times n must not take
// sixteen times as long (min of 7 runs).
func TestRev2LinkTaskTypeGroupLinear(t *testing.T) {
	// Manager (2026-11-26): no garbage collection while timing; a collection scanning the
	// whole live parse once per call swung the ratio by ±1 at these sizes.
	if testing.Short() {
		t.Skip("wall-clock growth ratio: flakes under a loaded machine at these sizes; scripts/check full tier (manager, 2026-11-26)")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	// The two sizes are timed in turn, round after round, each keeping its
	// best: a burst of load falls on both alike, not on the big one alone
	// (the TestIndexCommentRunLinear premise). Sizes 2000 and 8000: a longer base.
	prep := func(n int) string {
		var names []string
		for i := range n {
			names = append(names, fmt.Sprintf("T%d", i))
		}
		return "type " + strings.Join(names, ",")
	}
	time1 := func(key string) time.Duration {
		x := &facts{dir: "p", pkgs: []string{"p", "p"}, bare: map[string]bool{}, qual: map[string]bool{}}
		x.unit.Decls = []string{key}
		items := []*Item{{}}
		words := map[string]bool{"Unrelated": true}
		st := time.Now()
		linkTask(items, []*facts{x}, words)
		return time.Since(st)
	}
	kS, kB := prep(2000), prep(8000)
	time1(kS)
	small, big := time.Hour, time.Hour
	for range 7 {
		small = min(small, time1(kS))
		big = min(big, time1(kB))
	}
	if ratio := float64(big) / float64(max(small, 1)); ratio > 8 {
		t.Errorf("type group of 2000 names: %v, of 8000: %v (x%.1f, linear is x4): linkTask is quadratic in a key's names", small, big, ratio)
	}
}
