package display

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// TestUnsafeIsTheRule spells the rule out again from the Unicode tables,
// independently of Unsafe, and compares the two over every code point; then
// checks Safe and SafeLine against Unsafe over every code point.
func TestUnsafeIsTheRule(t *testing.T) {
	slash := map[rune]bool{}
	for _, r := range []rune("᜵⁁⁄∕╱⟋⧸⼃〳㇓／\U0001d23a" +
		"∖╲⟍⧵⧹㇔﹨＼\U0001d20f\U0001d23b̷̸⃥⃫") {
		slash[r] = true
	}
	assigned := []*unicode.RangeTable{unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		cn := !unicode.In(r, assigned...)
		want := cn || slash[r] || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, unicode.Zl, unicode.Zp,
			unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector, unicode.Bidi_Control, unicode.Join_Control)
		if Unsafe(r) != want {
			t.Fatalf("Unsafe(%U) = %v, the properties say %v", r, Unsafe(r), want)
		}
		if r >= 0xd800 && r < 0xe000 {
			continue // not encodable in UTF-8
		}
		in := "a" + string(r) + "b"
		keep := r == '\n' || r == '\t'
		if got := strings.ContainsRune(Safe(in), r); got == want && !keep {
			t.Fatalf("Safe(%+q) = %+q: raw %v, Unsafe %v", in, Safe(in), got, want)
		}
		if line := SafeLine(in); strings.ContainsRune(line, '\n') || strings.ContainsRune(line, r) && want && r != '\t' {
			t.Fatalf("SafeLine(%+q) = %+q", in, line)
		}
		if out := Safe("/" + string(r)); unicode.Is(unicode.M, r) && strings.ContainsRune(out, r) {
			t.Fatalf("Safe kept the mark %U on a slash raw: %+q", r, out)
		}
		if s := Safe(in); Safe(s) != s || SafeLine(SafeLine(in)) != SafeLine(in) {
			t.Fatalf("not idempotent on %+q", in)
		}
	}
	// Ordinary writing passes untouched.
	for _, s := range []string{"héllo 世界", "ノート/丿", "Ελληνικά", "a b", "x ≠ y", "é"} {
		if Safe(s) != s {
			t.Errorf("Safe(%+q) = %+q", s, Safe(s))
		}
	}
}

func TestLogfEscapesItsArguments(t *testing.T) {
	var buf bytes.Buffer
	prev, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() { log.SetOutput(prev); log.SetFlags(flags) }()
	Logf("x %v %q %d\n%s", "a\x1b[2Jb\nforged", "q‮", 7, Lines("stack\n\tframe\x07"))
	want := "x a\\x1b[2Jb\\x0aforged \"q\\u202e\" 7\nstack\n\tframe\\x07\n"
	if buf.String() != want {
		t.Fatalf("Logf wrote %q, want %q", buf.String(), want)
	}
}

// TestLogLinesGoThroughLogf: no package of the editor writes to the
// standard logger except through Logf and Fatalf, whose arguments are made
// safe; log.Printf and its kin would hand a raw value to the terminal.
func TestLogLinesGoThroughLogf(t *testing.T) {
	root := filepath.Join("..", "..")
	var bad []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "refs", "testdata", ".git", ".claude", "proto": // proto/design is the offline picture generator
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil && path != root {
				return filepath.SkipDir // a module of its own (embed/fyne, cmd/miniharness): not this module's code
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
		if err != nil {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			// id.Obj is nil for a package name (a local variable named
			// log has one).
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "log" && id.Obj == nil && sel.Sel.Name != "SetOutput" &&
				sel.Sel.Name != "Writer" && sel.Sel.Name != "SetFlags" && sel.Sel.Name != "Flags" && sel.Sel.Name != "Output" {
				bad = append(bad, path+": log."+sel.Sel.Name)
			}
			return true
		})
		return nil
	})
	if len(bad) > 0 {
		t.Fatalf("log calls outside display.Logf:\n%s", strings.Join(bad, "\n"))
	}
}
