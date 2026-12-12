package reviewdoc

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// oracleQualifiedNames is qualifiedNames at f2bd853e.
func oracleQualifiedNames(keys []string, pkgs ...string) []string {
	var out []string
	add := func(n string) {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	for _, k := range keys {
		k, _, _ = strings.Cut(k, "#")
		var names []string
		switch {
		case strings.HasPrefix(k, "func ("):
			recv, name, ok := strings.Cut(strings.TrimPrefix(k, "func ("), ") ")
			if !ok {
				continue
			}
			add(recv + "." + name)
			names = append(names, recv+"."+name, name)
		case strings.HasPrefix(k, "func "):
			names = append(names, strings.TrimPrefix(k, "func "))
		case strings.HasPrefix(k, "type "):
			names = append(names, strings.Split(strings.TrimPrefix(k, "type "), ",")...)
		}
		for _, p := range pkgs {
			if p == "" || p == "." || p == "/" {
				continue
			}
			for _, n := range names {
				add(p + "." + n)
			}
		}
	}
	return out
}

func TestHyd2QualifiedNamesMatchesOracle(t *testing.T) {
	cases := []struct {
		keys []string
		pkgs []string
	}{
		{
			keys: []string{"func Load", "func (T) Load", "func (*T) Load", "func (T[K]) Load", "func Load#2", "func init", "func init#2", "func _", "type A,B,A", "func Ünï"},
			pkgs: []string{"", ".", "/", "util", "util", "util_test"},
		},
		{
			keys: []string{"func (bad", "import", "package", "var _", ""},
			pkgs: []string{"p"},
		},
	}
	for i, tc := range cases {
		got := qualifiedNames(tc.keys, tc.pkgs...)
		want := oracleQualifiedNames(tc.keys, tc.pkgs...)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d: got %v, want %v", i, got, want)
		}
	}
}

func TestHyd2LinkTaskAmbiguousAndEdgeCases(t *testing.T) {
	makeItem := func(id byte, title string) *Item {
		var c ContentID
		c[0] = id
		return &Item{Content: c, Header: Header{Title: title}}
	}

	// Ambiguous package name "util" in two different directories ("a/util" and "b/util"),
	// plus an external test package "util_test" in "a/util", plus methods vs funcs,
	// init, "_", "", and non-ASCII names.
	items := []*Item{
		makeItem(1, "a/util/load.go"),
		makeItem(2, "b/util/load.go"),
		makeItem(3, "a/util/load_test.go"),
		makeItem(4, "cmd/app/main.go"),
		makeItem(5, "a/util/caller.go"),
		makeItem(6, "b/util/caller.go"),
		makeItem(7, "c/other/caller.go"),
	}

	fs := []*facts{
		{
			dir:   "a/util",
			pkgs:  []string{"util", "util"},
			names: []string{"Load", "util.Load", "Ünï"},
			bare:  map[string]bool{},
			qual:  map[string]bool{},
		},
		{
			dir:   "b/util",
			pkgs:  []string{"util", "util"},
			names: []string{"Load", "util.Load"},
			bare:  map[string]bool{},
			qual:  map[string]bool{},
		},
		{
			dir:   "a/util",
			pkgs:  []string{"util_test", "util"},
			names: []string{"TestLoad"},
			bare:  map[string]bool{"Load": true, "init": true, "_": true},
			qual:  map[string]bool{"util.Load": true},
		},
		{
			dir:   "cmd/app",
			pkgs:  []string{"main", "app"},
			names: []string{"main"},
			bare:  map[string]bool{"Load": true},
			qual:  map[string]bool{"util.Load": true},
		},
		{
			dir:   "a/util",
			pkgs:  []string{"util"},
			names: []string{"helperA"},
			bare:  map[string]bool{},
			qual:  map[string]bool{"util.Load": true},
		},
		{
			dir:   "b/util",
			pkgs:  []string{"util"},
			names: []string{"helperB"},
			bare:  map[string]bool{},
			qual:  map[string]bool{"util.Load": true},
		},
		{
			dir:   "c/other",
			pkgs:  []string{"other"},
			names: []string{"helperC"},
			bare:  map[string]bool{"Ünï": true},
			qual:  map[string]bool{"util.Ünï": true},
		},
	}
	fs[0].unit.Decls = []string{"func init", "func _", "func (T) Load", "func (*T) Load", "func (T[K]) Load", "func Load", "func Ünï"}
	fs[1].unit.Decls = []string{"func Load", "func Load#2"}
	fs[2].unit.Decls = []string{"func TestLoad"}
	fs[3].unit.Decls = []string{"func main"}

	words := map[string]bool{
		"util.Load": true,
		"util.Ünï":  true,
		"init":      true,
		"_":         true,
		"":          true,
	}

	clone := func() ([]*Item, []*facts) {
		ci, cf := make([]*Item, len(items)), make([]*facts, len(items))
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
		if !reflect.DeepEqual(gi[i].Task, wi[i].Task) || !reflect.DeepEqual(gf[i].extra, wf[i].extra) {
			t.Fatalf("item %d (%s): got (%+v, %+v), want (%+v, %+v)", i, gi[i].Header.Title, gi[i].Task, gf[i].extra, wi[i].Task, wf[i].extra)
		}
	}
}
