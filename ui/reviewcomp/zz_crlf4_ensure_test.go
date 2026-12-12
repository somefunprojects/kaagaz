package reviewcomp

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// crlf4Ends are the terminators a raw base mixes: LF, CRLF, a lone CR, and
// a lone CR before CRLF.
var crlf4Ends = []string{"\n", "\r\n", "\r", "\r\r\n"}

// crlf4Lines is a random raw text's lines, each with its terminator; the
// last one may have none.
func crlf4Lines(rng *rand.Rand, n int) []string {
	words := []string{"a", "b", "x", "", " ", "\tq", "zz", "}"}
	out := make([]string, n)
	for i := range out {
		w := words[rng.Intn(len(words))]
		if rng.Intn(6) == 0 {
			w = "\r" + w // a CR at the row's start
		}
		out[i] = w + crlf4Ends[rng.Intn(len(crlf4Ends))]
	}
	if n > 0 && rng.Intn(3) == 0 {
		out[n-1] = strings.TrimRight(out[n-1], "\r\n")
		if out[n-1] == "" {
			out[n-1] = "eof"
		}
		if rng.Intn(2) == 0 {
			out[n-1] += "\r" // a lone CR at EOF
		}
	}
	return out
}

// crlf4Home is BaseHome of every byte of base, as "id:ok" per byte.
func crlf4Home(snap *Snapshot, path string, n int) []string {
	out := make([]string, n)
	for off := range n {
		id, ok := snap.BaseHome(path, off)
		out[off] = fmt.Sprintf("%v:%v", id, ok)
	}
	return out
}

// crlf4Diff names the first bytes where two BaseHome sweeps differ.
func crlf4Diff(base string, a, b []string) string {
	var s []string
	for i := range a {
		if a[i] != b[i] {
			s = append(s, fmt.Sprintf("byte %d (%q): before %s, after %s", i, base[max(0, i-3):min(len(base), i+4)], a[i], b[i]))
			if len(s) == 4 {
				break
			}
		}
	}
	return strings.Join(s, "; ")
}

// The promise: BaseHome agrees before and after EnsureDoc, for a past-cap
// copy of a file with mixed raw endings (lone CR, "\r\r\n", a BOM), every
// byte of its base.
//
// Fails (also on editor 67573d386, which fails 16 of these seeds, and more):
// before EnsureDoc, BaseHome answers from the copy's own parts (the review's
// diff, made on raw bytes, where "x\r\r\n" is two lines and a lone CR ends a
// line); after it, from the copy's window, which paints the tint's diff (made
// on lfOnly bytes, where "x\r\r\n" is one line) and any neighbour's run on
// its lines. Where a lone CR or "\r\r\n" sits at a change's edge, or a line's
// ending changes between a lone CR and CRLF, the two diffs cut the change
// differently:
//   - before false, after true: the tint paints a run removed in the copy's
//     window (a neighbour item's that is no live excerpt, or "L4b\r" whose
//     ending became "\r\r\n") that no part of the copy has;
//   - before true, after false: a part of the review removes "\r\n", the
//     second half of "\r\r\n", which the tint can never paint.
//
// A comment on such a byte has a home in the code view or not depending on
// whether the copy was opened. Seed 25 passes on editor only because editor
// mapped the tint's run to bytes 42..42 (empty) instead of "L4b\r".
func TestZZCRLF4PastCapBaseHomeAcrossEnsureDoc(t *testing.T) {
	for i, c := range []struct{ old, new string }{
		// a neighbour's run (no live item) painted after; "\tq\r" -> "\tq\r\r\n" painted as removed after
		{"L0b\r\nL1a\r\nL2\tq\rL3\rx\rL4\r\tq\rL5b\r\r\nL6b\r\r\nL7b\nL8a\rL9a\rL10\tq\r\nL11}\n",
			"L0b\r\nL1a\r\nNL3\rx\rL4\r\tq\r\r\nL5b\r\r\nL6b\r\r\nNL8a\rL9a\r\r\nL10\tq\r\nL11}\n"},
		// the review removes "\r\n" of "L9 \r\r\n": shown before, never painted after
		{"L0zz\rL1\r\r\nL2x\rL3 \nL4\r\tq\r\nL5zz\r\nL6zz\r\r\nL7zz\nL8b\r\r\nL9 \r\r\nL10b\nL11 \r\nL12\tq\rL13\tq\r",
			"L0zz\rL1\r\r\nL2x\rNL3 \nL4\r\tq\rL5zz\r\nL6zz\r\r\nNL8b\r\r\nL9 \rL10b\nL11 \r\nNL13\tq\r"},
		// "L4b\r" -> "L4b\r\r\n": the review puts in a line, the tint paints "L4b" removed
		{"L0\r \nL1}\nL2zz\r\r\nL3\ra\r\r\nL4b\rL5}\rL6a\r\nL7 \r\r\n",
			"L0\r \nL1}\nNL3\ra\r\r\nL4b\r\r\nL5}\rL6a\r\nL7 \r\r\n"},
	} {
		t.Run(fmt.Sprint("case", i), func(t *testing.T) { crlf4PastCap(t, c.old, c.new) })
	}
	rng := rand.New(rand.NewSource(7))
	for iter := 0; iter < 60; iter++ {
		lines := crlf4Lines(rng, 6+rng.Intn(10))
		for i := range lines {
			lines[i] = fmt.Sprintf("L%d", i) + lines[i]
		}
		pre := ""
		if iter%3 == 0 {
			pre = string(bom)
		}
		flip := iter%2 == 1
		var nl []string
		for i, l := range lines {
			switch {
			case i%5 == 2 && rng.Intn(2) == 0: // removed
			case i%5 == 3:
				nl = append(nl, "N"+l)
			case flip && i%5 == 4: // the line's ending alone changes
				body := strings.TrimRight(l, "\r\n")
				nl = append(nl, body+crlf4Ends[(slices.Index(crlf4Ends, l[len(body):])+1+rng.Intn(3))%len(crlf4Ends)])
			default:
				nl = append(nl, l)
			}
		}
		oldText := pre + strings.Join(lines, "")
		newText := pre + strings.Join(nl, "")
		t.Run(fmt.Sprint(iter), func(t *testing.T) { crlf4PastCap(t, oldText, newText) })
	}
}

// crlf4PastCap checks BaseHome of every base byte of z_mod.txt, a past-cap
// copy (MaxFiles 1), before and after its EnsureDoc.
func crlf4PastCap(t *testing.T, oldText, newText string) {
	t.Helper()
	oldFiles := map[string]string{"a_cap.go": "package p\n\nfunc Cap() int { return 1 }\n", "z_mod.txt": oldText}
	newFiles := map[string]string{"a_cap.go": "package p\n\nfunc Cap() int { return 2 } //nolint\n", "z_mod.txt": newText}
	dCap := view.NewDocument(newFiles["a_cap.go"], buffer.Options{})
	t.Cleanup(dCap.Close)
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)
	snap := src.Update(doc, Options{MaxFiles: 1})
	var def []view.Item
	for _, it := range findFileTextItems(snap, "z_mod.txt") {
		if it.Text.Doc == nil && it.Text.EnsureDoc != nil {
			def = append(def, it)
		}
	}
	if len(def) == 0 {
		t.Skip("premise: no deferred past-cap copy")
	}
	before := crlf4Home(snap, "z_mod.txt", len(oldText))
	for _, it := range def {
		if it.Text.EnsureDoc() == nil {
			t.Fatal("premise: EnsureDoc returned nil")
		}
	}
	after := crlf4Home(snap, "z_mod.txt", len(oldText))
	if d := crlf4Diff(oldText, before, after); d != "" {
		t.Errorf("base %q, new %q: BaseHome disagrees across EnsureDoc: %s", oldText, newText, d)
	}
}
