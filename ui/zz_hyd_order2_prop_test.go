package ui

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Property test over real diffcore/changeset/ledger/reviewdoc documents with
// random edits (BOF/EOF pure deletions, adjacent hunks, replacements,
// additions, renames, CRLF, whole-file items) and random stops (mid-hunk,
// overlapping, repeated, base:, context):
//   - every changed line is either covered or in exactly one "not ordered" place
//   - no "not ordered" place overlaps a covered line or a rowsShown hunk
//   - pasting all citable "not ordered" places back as stops covers every
//     changed line, leaving only items with no lines.
func TestZZHydOrder2CoverageAndPasteBackProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261202))
	for trial := range 100 {
		var files []*changeset.FileChange

		// File 0: random line edits on LF text (including BOF/EOF deletions & adjacent hunks).
		baseLines := makeLines(rng, 25, "\n")
		nowLines := mutateLines(rng, baseLines)
		fc0 := makeFileChange(t, "a.txt", "a.txt", changeset.Modified, []byte(strings.Join(baseLines, "\n")+"\n"), []byte(strings.Join(nowLines, "\n")+"\n"))
		files = append(files, fc0)

		// File 1: renamed file with random edits on CRLF text.
		if rng.Intn(2) == 0 {
			rBase := makeLines(rng, 16, "\r\n")
			rNow := mutateLines(rng, rBase)
			fc1 := makeFileChange(t, "old.txt", "new.txt", changeset.Renamed, []byte(strings.Join(rBase, "\r\n")+"\r\n"), []byte(strings.Join(rNow, "\r\n")+"\r\n"))
			files = append(files, fc1)
		}

		// File 2: pure rename or deleted file.
		switch rng.Intn(3) {
		case 0:
			files = append(files, &changeset.FileChange{
				Status: changeset.Renamed, OldPath: "pure_a.txt", NewPath: "pure_b.txt",
				Old:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte("same\nline\n")},
				New:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte("same\nline\n")},
				Changes: []changeset.Change{{Kind: changeset.KindRename, Path: "pure_b.txt", From: "pure_a.txt", Similarity: 100}},
			})
		case 1:
			del := []byte("gone1\ngone2\ngone3\n")
			fc2 := makeFileChange(t, "gone.txt", "", changeset.Deleted, del, nil)
			files = append(files, fc2)
		}

		cs := &changeset.ChangeSet{
			Base:  changeset.Rev{Tree: fmt.Sprintf("tree-%d", trial), Manifest: fmt.Sprintf("man-%d", trial)},
			Files: files,
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatalf("trial %d ledger.Build: %v", trial, err)
		}
		doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
		if err != nil {
			t.Fatalf("trial %d reviewdoc.Build: %v", trial, err)
		}
		co := nextCallOrder(nil, doc)
		x := newOrderIndex(co, nil)
		if len(x.hunks) == 0 {
			continue
		}

		// Generate random valid stops (overlapping, repeated, mid-hunk, base:, context).
		var stops []orderStop
		for range 1 + rng.Intn(8) {
			hk := x.hunks[rng.Intn(len(x.hunks))]
			baseSide := rng.Intn(3) == 0
			var name string
			var maxL, lo, hi int
			if baseSide && hk.bt >= hk.bf {
				name = hk.baseName
				maxL = x.baseLines[name]
				lo, hi = hk.bf, hk.bt
			} else if !baseSide && hk.nt >= hk.nf {
				name = hk.newName
				maxL = hk.nt + 2
				lo, hi = hk.nf, hk.nt
			} else {
				continue
			}
			f := max(1, lo-rng.Intn(2)+rng.Intn(max(1, hi-lo+1)))
			to := min(max(1, maxL), f+rng.Intn(4))
			if to < f {
				to = f
			}
			s := orderStop{base: baseSide, name: name, from: f, to: to}
			if len(x.hits(s)) > 0 {
				stops = append(stops, s)
			}
		}
		// Add a context stop occasionally.
		if rng.Intn(2) == 0 {
			stops = append(stops, orderStop{context: true, name: "a.txt", path: "a.txt", from: 1, to: 1})
		}

		wk := deriveWalk(&agentOrder{stops: stops}, x)

		// Check 1: every changed line is either covered or in exactly one not-ordered place.
		type lineKey struct {
			base bool
			name string
			line int
		}
		newCov := map[string][][2]int{}
		baseCov := map[string][][2]int{}
		for _, s := range stops {
			if s.context {
				continue
			}
			if s.base {
				baseCov[s.name] = append(baseCov[s.name], [2]int{s.from, s.to})
			} else {
				newCov[s.name] = append(newCov[s.name], [2]int{s.from, s.to})
			}
		}
		inRanges := func(rs [][2]int, l int) bool {
			for _, r := range rs {
				if r[0] <= l && l <= r[1] {
					return true
				}
			}
			return false
		}
		notOrderedCounts := map[lineKey]int{}
		var notOrderedNoLines []string
		var pasteStops []orderStop
		for _, p := range wk.places[wk.nstops:] {
			if p.from == 0 {
				notOrderedNoLines = append(notOrderedNoLines, p.cite())
				continue
			}
			pasteStops = append(pasteStops, orderStop{base: p.base, name: p.name, from: p.from, to: p.to})
			for l := p.from; l <= p.to; l++ {
				notOrderedCounts[lineKey{p.base, p.name, l}]++
			}
		}
		for _, h := range x.hunks {
			for l := h.nf; l <= h.nt; l++ {
				cov := inRanges(newCov[h.newName], l)
				tail := notOrderedCounts[lineKey{false, h.newName, l}]
				if cov && tail != 0 {
					t.Fatalf("trial %d: new line %s:%d covered AND in not-ordered (%d)", trial, h.newName, l, tail)
				}
				if !cov && tail != 1 {
					t.Fatalf("trial %d: new line %s:%d uncovered, tail count=%d (want 1)", trial, h.newName, l, tail)
				}
			}
			shown := rowsShown(newCov[h.newName], h)
			for l := h.bf; l <= h.bt; l++ {
				cov := shown || inRanges(baseCov[h.baseName], l)
				tail := notOrderedCounts[lineKey{true, h.baseName, l}]
				if cov && tail != 0 {
					t.Fatalf("trial %d: base line %s:%d covered (shown=%v) AND in not-ordered (%d)", trial, h.baseName, l, shown, tail)
				}
				if !cov && tail != 1 {
					t.Fatalf("trial %d: base line %s:%d uncovered, tail count=%d (want 1)", trial, h.baseName, l, tail)
				}
			}
		}

		// Check 2: pasting all citable uncovered places back leaves only items with no lines.
		allStops := append(append([]orderStop(nil), stops...), pasteStops...)
		wk2 := deriveWalk(&agentOrder{stops: allStops}, x)
		for _, p := range wk2.places[wk2.nstops:] {
			if p.from != 0 {
				t.Fatalf("trial %d: after pasting uncovered back, %q still uncovered", trial, p.cite())
			}
		}
		if len(wk2.places[wk2.nstops:]) != len(notOrderedNoLines) {
			t.Fatalf("trial %d: no-line items changed from %d to %d", trial, len(notOrderedNoLines), len(wk2.places[wk2.nstops:]))
		}
	}
}

func makeLines(rng *rand.Rand, n int, sep string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("L%02d", i+1)
	}
	return out
}

func mutateLines(rng *rand.Rand, base []string) []string {
	var out []string
	i := 0
	for i < len(base) {
		op := rng.Intn(6)
		switch op {
		case 0: // delete 1..2 lines (can hit BOF, middle, or EOF)
			skip := 1 + rng.Intn(min(2, len(base)-i))
			i += skip
		case 1: // replace 1..2 lines with 1..3 lines
			del := 1 + rng.Intn(min(2, len(base)-i))
			add := 1 + rng.Intn(3)
			for k := range add {
				out = append(out, fmt.Sprintf("rep_%d_%d", i, k))
			}
			i += del
		case 2: // insert 1..2 lines before current
			add := 1 + rng.Intn(2)
			for k := range add {
				out = append(out, fmt.Sprintf("ins_%d_%d", i, k))
			}
			out = append(out, base[i])
			i++
		default: // keep unchanged (creates 1+ unchanged line gaps -> adjacent hunks)
			out = append(out, base[i])
			i++
		}
	}
	return out
}

func makeFileChange(t *testing.T, oldPath, newPath string, status changeset.Status, oldData, newData []byte) *changeset.FileChange {
	t.Helper()
	var cs []changeset.Change
	switch status {
	case changeset.Deleted:
		cs = append(cs, changeset.Change{Kind: changeset.KindDelete, Path: oldPath, OldMode: changeset.ModeFile, Content: changeset.Text})
	case changeset.Renamed:
		cs = append(cs, changeset.Change{Kind: changeset.KindRename, Path: newPath, From: oldPath, Similarity: 70})
	}
	p := newPath
	if p == "" {
		p = oldPath
	}
	res, err := diffcore.Diff(context.Background(), bytetext.New(oldData), bytetext.New(newData), diffcore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range res.Hunks {
		cs = append(cs, changeset.Change{Kind: changeset.KindHunk, Path: p, Hunks: res.Hunks[i : i+1 : i+1]})
	}
	return &changeset.FileChange{
		Status:  status,
		OldPath: oldPath,
		NewPath: newPath,
		Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldData},
		New:     changeset.Entry{Mode: changeset.ModeFile, Data: newData},
		Changes: cs,
	}
}
