package view

import (
	"testing"
)

// Width order (front, 2026-11-24): the name, then the declaration's
// crumb, then the nearest directory, then farther ones; the Yield
// counters fold before any crumb goes, the others never go for one.
func TestHeaderDeclOrder(t *testing.T) {
	th := Theme{}.Resolve()
	for _, decl := range []string{"func (Größe) Breite", "type Box", "func averyveryverylongfunctionnameindeed"} {
		seen := map[string]bool{}
		for w := float32(60); w <= 1400; w += 3 {
			base := HeaderSpec{Help: true, Crumbs: []string{"root", "internal", "godecl"}, Name: "godecl.go", Counters: []Counter{
				{Text: "saved", Yield: true}, {Text: "claude · working"}, {Text: "Ln 3, Col 4", Quiet: true, Yield: true},
			}}
			with := base
			with.Decl = decl
			a, b := LayoutHeader(&th, w, base, mono), LayoutHeader(&th, w, with, mono)
			d := b.Decl
			short := decl
			if r := []rune(decl); len(r) > MinName+1 {
				short = cutEnd(r, MinName)
			}
			var used float32
			for _, c := range b.Crumbs {
				used += c.W
			}
			// a directory shows without it only in less room than its least form
			if len(b.Crumbs) > 0 && d.W == 0 && used >= mono(short, false, false) || d.W > 0 && b.Name.W == 0 || a.Name.W > 0 && b.Name.W == 0 {
				t.Fatalf("%q at %v: out of order: %+v", decl, w, b)
			}
			if len(b.Crumbs) > 1 && d.Text != decl {
				t.Fatalf("%q at %v: a farther directory before the whole declaration: %+v", decl, w, b)
			}
			if a.Crumbs == nil && b.Crumbs != nil {
				t.Fatalf("%q at %v: a crumb appeared", decl, w)
			}
			has := func(l HeaderLayout, of int) bool {
				for _, c := range l.Counters {
					if c.Of == of {
						return true
					}
				}
				return false
			}
			if has(a, 1) != has(b, 1) {
				t.Fatalf("%q at %v: the agent's counter changed for the crumb", decl, w)
			}
			if d.W > 0 {
				if d.X < b.Next.X+b.Next.W || (len(b.Counters) > 0 && d.X+d.W > b.Counters[len(b.Counters)-1].X) {
					t.Fatalf("%q at %v: the crumb overlaps: %+v in %+v", decl, w, d, b)
				}
				if r := []rune(d.Text); d.Text != decl && len(r) <= MinName {
					t.Fatalf("%q at %v: cut to %q", decl, w, d.Text)
				}
				if b.Next.W == 0 || b.Next.On {
					t.Fatalf("%q at %v: no right arrow, off, before the crumb", decl, w)
				}
			}
			switch {
			case d.W == 0:
				seen["gone"] = true
			case d.Text == decl:
				seen["whole"] = true
			default:
				seen["cut"] = true
			}
			if d.W > 0 && len(b.Crumbs) == 0 {
				seen["before a directory"] = true
			}
		}
		if !seen["gone"] || !seen["whole"] || !seen["before a directory"] || !seen["cut"] && len([]rune(decl)) > MinName+1 {
			t.Fatalf("%q: widths gave %v", decl, seen)
		}
	}
}

// The decl crumb follows the name: with the name stepped away (left arrow
// past the full width) there is none.
func TestHeaderDeclOnlyAfterTheName(t *testing.T) {
	th := Theme{}.Resolve()
	h := HeaderSpec{Crumbs: []string{"a", "bbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccc"}, Name: "file.go", Back: 3, Decl: "func X"}
	if l := LayoutHeader(&th, 260, h, mono); l.Name.W > 0 || l.Decl.W > 0 {
		t.Fatalf("stepped left: %+v", l)
	}
}
