package front

// Implementations through the front: an implementation's name is not the
// asked one, so its columns are converted when its range is one whole
// identifier, whichever; a crash mid-request is a RetryError.

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

func rangeJSON(path string, line, from, to int) string {
	uri, _ := goplsclient.PathToURI(path)
	b, _ := json.Marshal([]any{map[string]any{"uri": uri, "range": map[string]any{
		"start": map[string]int{"line": line, "character": from},
		"end":   map[string]int{"line": line, "character": to}}}})
	return string(b)
}

func TestImplementationsConvertAnyWholeName(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	a := filepath.Join(root, "a.go")
	h := newHooked(t, fk.options())
	ctx := context.Background()
	for _, c := range []struct {
		name        string
		from, to    int
		unconverted bool
	}{
		{"another name, whole", 4, 5, false}, // X in "var X = Hello()", asked at Hello
		{"a space and the name", 3, 5, true},
		{"part of a name", 9, 11, true},
	} {
		fk.set("impl.json", rangeJSON(a, 4, c.from, c.to))
		ans, err := h.Implementations(ctx, atCall(root), snapOf(t, a))
		if err != nil || len(ans.Locs) != 1 || ans.Locs[0].Unconverted != c.unconverted || !c.unconverted && ans.Locs[0].Col != c.from+1 {
			t.Fatalf("%s: %+v, %v", c.name, ans, err)
		}
	}
	// references keep the asked name's check
	fk.set("refs.json", rangeJSON(a, 4, 4, 5))
	if ans, err := h.References(ctx, atCall(root), snapOf(t, a)); err != nil || len(ans.Locs) != 1 || !ans.Locs[0].Unconverted {
		t.Fatalf("references: %+v, %v", ans, err)
	}
	if n := len(fk.methods("textDocument/implementation")); n != 3 {
		t.Fatalf("%d implementation requests", n)
	}
}

func TestImplementationsCrashMidRequest(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	h := newHooked(t, fk.options())
	h.answer(t, atCall(root))
	fk.set("crash", "")
	_, err := h.Implementations(context.Background(), atCall(root), snapOf(t, root+"/a.go"))
	var re *lookup.RetryError
	if !errors.As(err, &re) || re.Reason != "crashed" {
		t.Fatalf("Implementations on crash = %v", err)
	}
}

// Real gopls (not in -short): an interface's types, also in a _test.go
// file, through an embedded interface and for a generic type; a concrete
// type's interfaces.
func TestRealGoplsImplementations(t *testing.T) {
	bin := realGopls(t)
	root := realTemp(t)
	write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.22\n")
	src := "package p\n\n" +
		"type Shape interface{ Area() int }\n" + // 3
		"type Solid interface {\n\tShape\n\tVolume() int\n}\n" + // 4-7
		"type Sq struct{}\n" + // 8
		"func (Sq) Area() int { return 1 }\n" + // 9
		"type Cube struct{}\n" + // 10
		"func (Cube) Area() int   { return 1 }\n" + // 11
		"func (Cube) Volume() int { return 1 }\n" + // 12
		"type Box[T any] struct{ v T }\n" + // 13
		"func (Box[T]) Area() int { return 2 }\n" + // 14
		"func (Sq) String() string { return \"\" }\n" // 15
	write(t, filepath.Join(root, "p.go"), src)
	write(t, filepath.Join(root, "p_test.go"), "package p\n\ntype fake struct{}\n\nfunc (fake) Area() int { return 0 }\n")
	h := newHooked(t, Options{Binary: bin})
	at := func(line, col int) []string {
		t.Helper()
		ans, err := h.Implementations(context.Background(), lookup.Loc{Path: filepath.Join(root, "p.go"), Line: line, Col: col}, snapOf(t, filepath.Join(root, "p.go")))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range ans.Locs {
			rel, err := filepath.Rel(root, l.Path)
			if err != nil || len(rel) > 2 && rel[:2] == ".." {
				rel = "outside"
			}
			out = append(out, rel+":"+strconv.Itoa(l.Line))
			if l.Unconverted && rel != "outside" {
				t.Errorf("unconverted %+v", l)
			}
		}
		slices.Sort(out)
		return out
	}
	if got := at(3, 6); !slices.Equal(got, []string{"p.go:10", "p.go:13", "p.go:4", "p.go:8", "p_test.go:3"}) { // Shape: Solid embeds it
		t.Errorf("Shape: %v", got)
	}
	if got := at(4, 6); !slices.Equal(got, []string{"p.go:10"}) { // Solid
		t.Errorf("Solid: %v", got)
	}
	if got := at(13, 6); !slices.Contains(got, "p.go:3") { // Box[T]
		t.Errorf("Box: %v", got)
	}
	if got := at(8, 6); !slices.Equal(got, []string{"p.go:3"}) { // Sq: Shape (fmt.Stringer only where fmt is imported)
		t.Errorf("Sq: %v", got)
	}
}

// Through an editor's handle (what serve gives the lookups): the asker's
// gate applies to implementations as to the other kinds.
func TestImplementationsThroughAHandle(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	a := filepath.Join(root, "a.go")
	h := newHooked(t, fk.options())
	fk.set("impl.json", rangeJSON(a, 4, 4, 5))
	on := h.Handle(root, ModeGopls, nil)
	defer on.Release()
	if ans, err := on.Implementations(context.Background(), atCall(root), snapOf(t, a)); err != nil || len(ans.Locs) != 1 {
		t.Fatalf("gopls mode: %+v, %v", ans, err)
	}
	off := h.Handle(root, ModeOff, nil)
	defer off.Release()
	if _, err := off.Implementations(context.Background(), atCall(root), snapOf(t, a)); err == nil {
		t.Fatal("off mode answered")
	}
	if n := len(fk.methods("textDocument/implementation")); n != 1 {
		t.Fatalf("%d implementation requests reached gopls, want 1 (the off handle's none)", n)
	}
}
