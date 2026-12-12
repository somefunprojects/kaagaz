package oracle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"

	dbuf "github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view/mdstyle"
)

type example struct {
	name, src string
	notes     bool
}

func gm() string {
	return filepath.Join(os.Getenv("HOME"), "go/pkg/mod/github.com/yuin/goldmark@v1.8.2")
}

func examples(t *testing.T) []example {
	notes := corpus(t) // first: a missing corpus fails even if the spec is skipped
	var out []example
	b, err := os.ReadFile(filepath.Join(gm(), "_test/spec.json"))
	if err != nil {
		t.Skip(err)
	}
	var spec []struct {
		Markdown string
		Example  int
		Section  string
	}
	if err := json.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	for _, s := range spec {
		out = append(out, example{name: fmt.Sprintf("cm%d %s", s.Example, s.Section), src: s.Markdown})
	}
	for _, f := range []string{"table", "strikethrough", "tasklist", "linkify"} {
		b, err := os.ReadFile(filepath.Join(gm(), "extension/_test", f+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range strings.Split(string(b), "//= = = = = = = = = = = = = = = = = = = = = = = =//") {
			parts := strings.Split(c, "//- - - - - - - - -//\n")
			if len(parts) < 3 || strings.Contains(parts[0], "OPTIONS") {
				continue
			}
			out = append(out, example{name: fmt.Sprintf("gfm-%s-%d", f, i+1), src: parts[1]})
		}
	}
	return append(out, notes...)
}

// corpus is view/testdata/mdcorpus, the fixed markdown view's tests read too.
func corpus(t *testing.T) []example {
	fs, _ := filepath.Glob("../../testdata/mdcorpus/*.md")
	var out []example
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) == 0 {
			t.Fatalf("empty corpus file view/testdata/mdcorpus/%s", filepath.Base(f))
		}
		out = append(out, example{name: filepath.Base(f), src: string(b), notes: true})
	}
	if len(out) == 0 {
		t.Fatal("no markdown in view/testdata/mdcorpus: the test corpus is missing or empty")
	}
	return out
}

// classes of a byte: c code, b bold, i italic, s strike, l link; "m" a
// marker (ours only); "-" not text.
type marks []string

func lineOf(src string, off int) int { return strings.Count(src[:off], "\n") }

// theirs is goldmark's view: a block kind per line, a class per text byte.
func theirs(src string) ([]string, marks) {
	md := goldmark.New(goldmark.WithExtensions(extension.GFM))
	b := []byte(src)
	doc := md.Parser().Parse(text.NewReader(b))
	n := strings.Count(src, "\n") + 1
	kinds := make([]string, n)
	cls := make(marks, len(src))
	for i := range cls {
		cls[i] = "-"
	}
	setLines := func(nd gast.Node, k string) {
		ls := nd.Lines()
		for i := 0; i < ls.Len(); i++ {
			s := ls.At(i)
			if s.Start < len(src) {
				kinds[lineOf(src, s.Start)] = k
			}
		}
	}
	firstText := func(nd gast.Node) int {
		pos := -1
		gast.Walk(nd, func(c gast.Node, enter bool) (gast.WalkStatus, error) {
			if t, ok := c.(*gast.Text); ok && enter && pos < 0 {
				pos = t.Segment.Start
			}
			return gast.WalkContinue, nil
		})
		return pos
	}
	var em, strong, strike, link, code int
	last := 0
	gast.Walk(doc, func(nd gast.Node, enter bool) (gast.WalkStatus, error) {
		d := 1
		if !enter {
			d = -1
		}
		switch x := nd.(type) {
		case *gast.Paragraph, *gast.TextBlock:
			if enter {
				setLines(nd, "para")
			}
		case *gast.Heading:
			if enter {
				setLines(nd, "heading")
			}
		case *gast.FencedCodeBlock, *gast.CodeBlock:
			if enter {
				setLines(nd, "code")
			}
		case *gast.HTMLBlock:
			if enter {
				setLines(nd, "html")
				if x.HasClosure() && x.ClosureLine.Start < len(src) {
					kinds[lineOf(src, x.ClosureLine.Start)] = "html"
				}
			}
		case *east.TableHeader, *east.TableRow:
			if enter {
				k := "trow"
				if _, ok := nd.(*east.TableHeader); ok {
					k = "thead"
				}
				if p := firstText(nd); p >= 0 {
					kinds[lineOf(src, p)] = k
				}
			}
		case *gast.Emphasis:
			if x.Level == 2 {
				strong += d
			} else {
				em += d
			}
		case *east.Strikethrough:
			strike += d
		case *gast.Link, *gast.Image:
			link += d
		case *gast.CodeSpan:
			code += d
		case *gast.RawHTML:
			if enter {
				for i := 0; i < x.Segments.Len(); i++ {
					s := x.Segments.At(i)
					for k := s.Start; k < s.Stop; k++ {
						cls[k] = "h"
					}
				}
			}
		case *gast.AutoLink:
			if enter {
				lb := x.Label(b)
				if k := bytes.Index(b[last:], lb); k >= 0 {
					for q := last + k; q < last+k+len(lb); q++ {
						cls[q] = "l"
					}
					last += k + len(lb)
				}
			}
		case *gast.Text:
			if enter && x.Segment.Stop <= len(src) {
				c := ""
				if code > 0 {
					c += "c"
				} else {
					if strong > 0 {
						c += "b"
					}
					if em > 0 {
						c += "i"
					}
				}
				if strike > 0 {
					c += "s"
				}
				if link > 0 {
					c += "l"
				}
				for k := x.Segment.Start; k < x.Segment.Stop; k++ {
					cls[k] = c
				}
				last = x.Segment.Stop
			}
		}
		return gast.WalkContinue, nil
	})
	for i, l := range strings.Split(src, "\n") {
		if kinds[i] == "" {
			kinds[i] = "other"
			if strings.Trim(l, " \t\r") == "" {
				kinds[i] = "blank"
			}
		}
	}
	return kinds, cls
}

var kindName = map[mdstyle.Kind]string{mdstyle.Blank: "blank", mdstyle.Para: "para", mdstyle.Heading: "heading",
	mdstyle.FenceBody: "code", mdstyle.ICode: "code", mdstyle.THead: "thead", mdstyle.TRow: "trow"}

func ours(src string) ([]string, marks) {
	var d mdstyle.Doc
	d.Update(dbuf.New(rope.FromString(src), dbuf.Options{}).Snapshot())
	kinds := make([]string, d.Lines())
	cls := make(marks, 0, len(src))
	for i := range d.Lines() {
		k, ok := kindName[d.Line(i).Kind]
		if k == "blank" && strings.Trim(strings.Split(src, "\n")[i], " \t\r") != "" {
			k = "other" // a line of container markers alone
		}
		if !ok {
			k = "other"
		}
		kinds[i] = k
		sp, _ := d.Spans(i)
		for _, s := range sp {
			c := ""
			switch s.Style {
			case mdstyle.Marker:
				c = "m"
			case mdstyle.Code:
				c = "c"
			}
			if s.Style != mdstyle.Code && s.Style != mdstyle.Marker {
				if s.Face&mdstyle.Bold != 0 && k != "heading" && k != "thead" {
					c += "b"
				}
				if s.Face&mdstyle.Italic != 0 {
					c += "i"
				}
				if s.Style == mdstyle.Strike {
					c += "s"
				}
				if s.Style == mdstyle.Link {
					c += "l"
				}
			}
			for range s.To - s.From {
				cls = append(cls, c)
			}
		}
		if i < d.Lines()-1 {
			cls = append(cls, "")
		}
	}
	return kinds, cls
}

func TestOracle(t *testing.T) {
	var ex, exOK, blines, blinesOK, bytesN, bytesOK, notesL, notesOK int
	miss := map[string]int{}
	var bad []string
	for _, e := range examples(t) {
		tk, tc := theirs(e.src)
		ok_ := true
		func() {
			defer func() {
				if r := recover(); r != nil {
					ok_ = false
					bad = append(bad, fmt.Sprintf("%s: PANIC %v", e.name, r))
				}
			}()
			ok_ = compare(e, tk, tc, &blines, &blinesOK, &bytesN, &bytesOK, &notesL, &notesOK, miss, &bad)
		}()
		if !e.notes {
			ex++
			if ok_ {
				exOK++
			}
		}
	}
	t.Logf("examples %d/%d exact (%.1f%%); block lines %d/%d (%.2f%%); text bytes %d/%d (%.2f%%); notes lines %d/%d (%.2f%%)",
		exOK, ex, pct(exOK, ex), blinesOK, blines, pct(blinesOK, blines), bytesOK, bytesN, pct(bytesOK, bytesN), notesOK, notesL, pct(notesOK, notesL))
	type kv struct {
		k string
		v int
	}
	var ms []kv
	for k, v := range miss {
		ms = append(ms, kv{k, v})
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i].v > ms[j].v })
	for i, m := range ms {
		if i < 25 {
			t.Logf("miss %5d  %s", m.v, m.k)
		}
	}
	if os.Getenv("ORACLE_V") != "" {
		for _, b := range bad {
			t.Log(b)
		}
	}
}

func pct(a, b int) float64 { return 100 * float64(a) / float64(max(b, 1)) }

func compare(e example, tk []string, tc marks, blines, blinesOK, bytesN, bytesOK, notesL, notesOK *int, miss map[string]int, bad *[]string) bool {
	ok := true
	k, c := ours(e.src)
	lines := strings.Split(e.src, "\n")
	for i := range tk {
		*blines++
		if e.notes {
			*notesL++
		}
		if i < len(k) && k[i] == tk[i] {
			*blinesOK++
			if e.notes {
				*notesOK++
			}
			continue
		}
		ok = false
		miss["block "+tk[i]+" as "+k[i]]++
		*bad = append(*bad, fmt.Sprintf("%s line %d %q: theirs %s ours %s", e.name, i, lines[i], tk[i], k[i]))
	}
	for i := range tc {
		if tc[i] == "-" || tc[i] == "h" || i >= len(c) || e.src[i] == '\n' {
			continue
		}
		*bytesN++
		if k := tk[lineOf(e.src, i)]; k == "heading" || k == "thead" {
			tc[i] = strings.Replace(tc[i], "b", "", 1) // ours bolds the whole heading
		}
		if tc[i] == c[i] || c[i] == "m" && e.src[i] == '\\' {
			*bytesOK++
			continue
		}
		ok = false
		miss["byte "+tc[i]+" as "+c[i]]++
		*bad = append(*bad, fmt.Sprintf("%s byte %d %q (line %d %q): theirs %q ours %q", e.name, i, e.src[i], lineOf(e.src, i), lines[lineOf(e.src, i)], tc[i], c[i]))
	}
	return ok
}
