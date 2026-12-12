package godecl

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"math/rand/v2"
	"strings"
	"testing"
)

const src = `package p

import "fmt"

// F does things.
// More doc.
func F() {
	fmt.Println()
}

var v = 1

// T is a type.
type T struct {
	A int
}

func (t *T) M() {}

type (
	U int
	V string
)
`

func TestParse(t *testing.T) {
	ds := Parse([]byte(src))
	want := []Decl{{"func", "F", 6, 8}, {"var", "v", 10, 10}, {"type", "T", 13, 15}, {"method", "M", 17, 17}, {"type", "U", 20, 20}, {"type", "V", 21, 21}}
	if fmt.Sprint(ds) != fmt.Sprint(want) {
		t.Fatalf("got %+v", ds)
	}
	for line, want := range map[int]string{0: "", 2: "", 4: "", 5: "", 6: "F", 7: "F", 8: "F", 9: "", 10: "v", 11: "", 13: "T", 15: "T", 16: "", 17: "M", 19: "", 20: "U", 21: "V", 22: ""} {
		d, ok := Enclosing(ds, line)
		if got := d.Name; ok != (want != "") || got != want {
			t.Errorf("line %d: got %q %v, want %q", line, got, ok, want)
		}
	}
}

// A declaration at or past the first error is not given: none rather than a
// misread one.
func TestParseError(t *testing.T) {
	broken := strings.Replace(src, "func (t *T) M() {}", "func (t *T) M() {", 1)
	ds := Parse([]byte(broken))
	if len(ds) != 3 || ds[2].Name != "T" {
		t.Fatalf("an unclosed method: got %+v", ds)
	}
	ds = Parse([]byte(strings.Replace(src, "fmt.Println()", "fmt.Println(`", 1)))
	if len(ds) != 0 {
		t.Fatalf("an unclosed raw string in the first func: got %+v", ds)
	}
	if ds := Parse([]byte("package p; func F() {\n\tx()\n}\n")); len(ds) != 1 || ds[0].Line != 0 || ds[0].End != 2 {
		t.Fatalf("a func on line 1: %+v", ds)
	}
	if ds := Parse([]byte("not go at all {{{")); ds != nil {
		t.Fatalf("not go: %+v", ds)
	}
}

// The text is read once per revision; a memo dropped knows nothing.
func TestMemoReadsOncePerRevision(t *testing.T) {
	var m Memo
	n := 0
	get := func(rev uint64, line int) {
		m.Enclosing(rev, func() []byte { n++; return []byte(src) }, line, len(src))
	}
	get(1, 7)
	get(1, 20)
	get(1, 2)
	if n != 1 {
		t.Fatalf("%d reads of one revision", n)
	}
	get(2, 7)
	if n != 2 {
		t.Fatalf("a new revision was not read")
	}
	m.Drop()
	if _, ok := m.Held(); ok {
		t.Fatal("a dropped memo holds a revision")
	}
}

func TestTooBig(t *testing.T) {
	if ds := Parse([]byte("package p\n" + strings.Repeat("func F() {}\n", MaxBytes/12+1))); ds != nil {
		t.Fatal("a file over MaxBytes was parsed")
	}
}

// reference is the plain answer: one parse of the whole text, declarations
// kept while they end before the first error and the next one begins no
// later than it.
func reference(src []byte) []Decl {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution|parser.AllErrors)
	if f == nil {
		return nil
	}
	tf := fset.File(f.Pos())
	stop := len(src) + 1
	if el, ok := err.(scanner.ErrorList); ok {
		for _, e := range el {
			stop = min(stop, e.Pos.Offset)
		}
	} else if err != nil {
		return nil
	}
	line := func(p token.Pos) int { return tf.PositionFor(p, false).Line - 1 } // lines of the text, not //line's
	var ds []Decl
	for i, d := range f.Decls {
		if err != nil && (i+1 == len(f.Decls) || tf.Offset(f.Decls[i+1].Pos()) > stop || tf.Offset(d.End()) >= stop) {
			break
		}
		switch d := d.(type) {
		case *ast.FuncDecl:
			k := "func"
			if d.Recv != nil {
				k = "method"
			}
			ds = append(ds, Decl{k, d.Name.Name, line(d.Type.Func), line(d.End())})
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			for _, sp := range d.Specs {
				var names []string
				switch sp := sp.(type) {
				case *ast.TypeSpec:
					names = []string{sp.Name.Name}
				case *ast.ValueSpec:
					for _, n := range sp.Names {
						names = append(names, n.Name)
					}
				}
				l := line(sp.Pos())
				if !d.Lparen.IsValid() {
					l = line(d.TokPos)
				}
				ds = append(ds, Decl{d.Tok.String(), strings.Join(names, ", "), l, line(sp.End())})
			}
		}
	}
	return ds
}

var pieces = []string{
	"func F%d(a int) int {\n\tif a > 0 {\n\t\treturn a\n\t}\n\treturn %d\n}\n\n",
	"// doc %d\n// more %d\nfunc (t *T) M%d() {\n\tx := `raw\nfunc Fake() {\n`\n\t_ = x\n}\n\n",
	"type T%d struct {\n\tA int // %d\n\tB string\n}\n\n",
	"var v%d = %d\n\n",
	"const (\n\tc%d = %d\n)\n\n",
	"/* block %d\nfunc InComment() {}\n%d */\n\n",
	"type (\n\tU%d int\n\tV%d string\n)\n\n",
	"func G%d() { _ = func() {} ; _ = %d }\n",
	"func S%d() {\n\ts := \"a string %d { ` /*\"\n\t_ = '}'\n\t_ = 0x%d\n}\n\n",
	"//line gen.y:%d\nfunc L%d() {\n\tprintln()\n}\n\n",
}

var edits = []string{"", "\"", "'", "//line x.y:9\n", "\nimport \"os\"\n", "package q\n", "}", "{", "`", "/*", "*/", "\n", "func ", "(", ")", "x", "\nfunc H() {\n", "\n}\n", "// c\n", "type", "\"", "\t", "\nvar y = 2\n"}

func genText(r *rand.Rand) []byte {
	var b strings.Builder
	b.WriteString("package p\n\nimport \"fmt\"\n\n")
	for i := range 3 + r.IntN(40) {
		b.WriteString(strings.ReplaceAll(pieces[r.IntN(len(pieces))], "%d", fmt.Sprint(i)))
	}
	return []byte(b.String())
}

// The memo answers as one plain parse of each revision would, in whatever
// order it is asked (texts with strings, runes, raw strings, comments and
// //line directives, edited at random).
func TestMemoMatchesAFullParse(t *testing.T) {
	seeds := 300
	if testing.Short() {
		seeds = 60
	}
	for seed := range seeds {
		r := rand.New(rand.NewPCG(uint64(seed), 7))
		text := genText(r)
		var m Memo
		for rev := uint64(1); rev < 30; rev++ {
			if rev > 1 { // an edit: delete some, insert some
				a := r.IntN(len(text) + 1)
				b := min(len(text), a+r.IntN(4)*r.IntN(8))
				ins := edits[r.IntN(len(edits))]
				text = append(append(append([]byte{}, text[:a]...), ins...), text[b:]...)
			}
			want := reference(text)
			lines := bytes.Count(text, []byte("\n")) + 1
			cur := text
			for q := range 6 {
				line := r.IntN(lines)
				if q == 0 {
					line = lines - 1 - r.IntN(min(lines, 5))
				}
				end := lineEnd(cur, line)
				got, ok := m.Enclosing(rev, func() []byte { return cur }, line, end)
				w, wok := Enclosing(want, line)
				if ok != wok || got != w {
					_, err := parser.ParseFile(token.NewFileSet(), "", cur, parser.SkipObjectResolution|parser.AllErrors)
					t.Logf("reference %+v", want)
					t.Fatalf("seed %d rev %d line %d: memo %+v %v, a full parse %+v %v (%v)\n%s", seed, rev, line, got, ok, w, wok, err, numbered(cur))
				}
			}
			if r.IntN(4) > 0 {
				continue // the next revision starts from what the questions taught
			}
			if all := m.All(rev, func() []byte { return cur }); fmt.Sprint(all) != fmt.Sprint(want) {
				_, err := parser.ParseFile(token.NewFileSet(), "", cur, parser.SkipObjectResolution|parser.AllErrors)
				t.Fatalf("seed %d rev %d: All %+v, a full parse %+v (%v)\n%s", seed, rev, all, want, err, numbered(cur))
			}
		}
	}
}

func lineEnd(src []byte, line int) int {
	off := 0
	for range line {
		off += bytes.IndexByte(src[off:], '\n') + 1
	}
	if i := bytes.IndexByte(src[off:], '\n'); i >= 0 {
		return off + i
	}
	return len(src)
}

func numbered(src []byte) string {
	var b strings.Builder
	for i, l := range strings.Split(string(src), "\n") {
		fmt.Fprintf(&b, "%3d %s\n", i, l)
	}
	return b.String()
}

// A text over SyncBytes is parsed elsewhere: no answer until it lands, then
// the newest revision asked; an older result is dropped; a memo dropped
// mid-parse keeps nothing and starts nothing.
func TestTryElsewhere(t *testing.T) {
	defer func(n int) { SyncBytes = n }(SyncBytes)
	SyncBytes = 10
	var m Memo
	var runs []func()
	start := func(f func()) { runs = append(runs, f) }
	src := func(s string) func() []byte { return func() []byte { return []byte(s) } }
	a := "package p\n\nfunc A() {\n\tx()\n}\n"
	b := "package p\n\nfunc B() {\n\tx()\n}\n"
	if _, _, ready := m.Try(1, len(a), src(a), 3, start); ready || len(runs) != 1 || m.Ready(1) {
		t.Fatalf("a big text answered here (%v) or started %d parses", ready, len(runs))
	}
	m.Try(2, len(b), src(b), 3, start) // a newer revision while the first is under way
	if len(runs) != 1 {
		t.Fatal("two parses at once")
	}
	runs[0]()
	if m.Ready(1) || !m.Ready(2) {
		t.Fatalf("after the parse: rev 1 %v, rev 2 %v; only the newest asked is kept", m.Ready(1), m.Ready(2))
	}
	if d, ok, ready := m.Try(2, len(b), src(b), 3, start); !ready || !ok || d.Name != "B" {
		t.Fatalf("rev 2: %+v %v %v", d, ok, ready)
	}
	m.Try(3, len(a), src(a), 3, start)
	m.Drop()
	runs[1]()
	if _, ok := m.Held(); ok || m.Ready(3) {
		t.Fatal("a parse that ended after Drop was kept")
	}
	m.Try(4, len(a), src(a), 3, start)
	if len(runs) != 2 {
		t.Fatal("a parse started after Drop")
	}
	// at SyncBytes exactly: here; one byte over: elsewhere
	var n Memo
	SyncBytes = len(a)
	if _, _, ready := n.Try(1, len(a), src(a), 3, start); !ready {
		t.Fatal("a text of SyncBytes was not parsed here")
	}
	if _, _, ready := n.Try(2, len(a)+1, src(a+" "), 3, start); ready {
		t.Fatal("a text over SyncBytes was parsed here")
	}
}
