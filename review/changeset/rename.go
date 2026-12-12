package changeset

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"

	"github.com/somefunprojects/kaagaz/review/likeness"
)

// Similarity thresholds, in percent (design, A6).
const (
	copyThreshold = 70
	// maxRenamePairs bounds inexact detection (likeness.MaxPairs): beyond
	// this many source-destination pairs, only exact renames and copies
	// are found, as with git's diff.renameLimit.
	maxRenamePairs = likeness.MaxPairs
)

// candidate is a file that may be the source or destination of a rename or
// copy.
type candidate struct {
	path string
	oid  string
	e    Entry
}

// pair is a detected rename or copy.
type pair struct {
	from, to string
	score    int
}

// eligible reports whether a file takes part in rename and copy detection:
// regular, non-empty files. Empty files carry no content to recognise; two
// of them are always "identical", so pairing them would be noise.
func eligible(c candidate) bool { return c.e.Mode.IsRegular() && c.e.size() > 0 }

// pairRenames finds renames among the deleted and added files, then copies
// of modified or deleted files among the added files left. Exact matches (same
// blob) come first, preferring the same base name; then inexact matches by
// line similarity, best score first. Each deleted file is renamed at most
// once; a file can be the source of many copies. Inputs are sorted by path,
// and so the result is deterministic.
func pairRenames(deleted, added, modified []candidate, huge int) (renames, copies []pair, warning string) {
	var srcs, dsts []candidate
	for _, c := range deleted {
		if eligible(c) {
			srcs = append(srcs, c)
		}
	}
	for _, c := range added {
		if eligible(c) {
			dsts = append(dsts, c)
		}
	}
	usedSrc := make([]bool, len(srcs))
	usedDst := make([]bool, len(dsts))

	// Exact renames.
	byOID := make(map[string][]int)
	for i, s := range srcs {
		byOID[s.oid] = append(byOID[s.oid], i)
	}
	for j, d := range dsts {
		best := -1
		for _, i := range byOID[d.oid] {
			if usedSrc[i] {
				continue
			}
			if best < 0 || (path.Base(srcs[i].path) == path.Base(d.path) && path.Base(srcs[best].path) != path.Base(d.path)) {
				best = i
			}
		}
		if best >= 0 {
			usedSrc[best], usedDst[j] = true, true
			renames = append(renames, pair{srcs[best].path, d.path, 100})
		}
	}

	// Inexact renames.
	var restSrc, restDst []candidate
	for i := range srcs {
		if !usedSrc[i] {
			restSrc = append(restSrc, srcs[i])
		}
	}
	for j := range dsts {
		if !usedDst[j] {
			restDst = append(restDst, dsts[j])
		}
	}
	inexact, warning := inexactPairs(restSrc, restDst, huge)
	renames = append(renames, inexact...)
	for _, pr := range inexact {
		usedSrc[slices.IndexFunc(srcs, func(c candidate) bool { return c.path == pr.from })] = true
		usedDst[slices.IndexFunc(dsts, func(c candidate) bool { return c.path == pr.to })] = true
	}
	sigs := make(map[string]*likeness.Sig)
	sig := func(c candidate) *likeness.Sig {
		s, ok := sigs[c.path+"\x00"+c.oid]
		if !ok && c.e.Data == nil {
			sigs[c.path+"\x00"+c.oid] = nil // content not held: exact matches only
		} else if !ok {
			s = likeness.New(c.e.Data, huge, false)
			sigs[c.path+"\x00"+c.oid] = s
		}
		return s
	}

	// Copies: sources are the base versions of modified and deleted files.
	var csrcs []candidate
	for _, c := range modified {
		if eligible(c) {
			csrcs = append(csrcs, c)
		}
	}
	csrcs = append(csrcs, srcs...)
	slices.SortFunc(csrcs, func(a, b candidate) int { return cmp.Compare(a.path, b.path) })
	var left []int
	for j := range dsts {
		if !usedDst[j] {
			left = append(left, j)
		}
	}
	likeCopies := len(left)*len(csrcs) <= maxRenamePairs
	if !likeCopies && len(left) > 0 {
		warning = cmp.Or(warning, fmt.Sprintf("copy detection limited to exact matches: %d sources × %d added files", len(csrcs), len(left)))
	}
	for _, j := range left {
		d := dsts[j]
		best, bestScore := -1, 0
		for i, s := range csrcs {
			sc := 0
			if s.oid == d.oid {
				sc = 100
			} else if likeCopies {
				if ds := sig(d); ds != nil {
					sc = likeness.Score(sig(s), ds, copyThreshold)
				}
			}
			if sc < copyThreshold {
				continue
			}
			better := sc > bestScore ||
				(sc == bestScore && path.Base(s.path) == path.Base(d.path) && path.Base(csrcs[best].path) != path.Base(d.path))
			if better {
				best, bestScore = i, sc
			}
		}
		if best >= 0 {
			copies = append(copies, pair{csrcs[best].path, d.path, bestScore})
		}
	}
	return renames, copies, warning
}

// inexactPairs pairs deleted with added files by line likeness
// (review/likeness): best score first, then the same base name, then by
// path; each file at most once. Past likeness.MaxPairs it pairs nothing
// and says so.
func inexactPairs(srcs, dsts []candidate, huge int) (renames []pair, warning string) {
	got, over, _ := likeness.Pairs(context.Background(), likeFiles(srcs), likeFiles(dsts), huge, false)
	if over {
		return nil, fmt.Sprintf("rename detection limited to exact matches: %d deleted × %d added files", len(srcs), len(dsts))
	}
	for _, p := range got {
		renames = append(renames, pair{p.From, p.To, p.Score})
	}
	return renames, ""
}

func likeFiles(cs []candidate) []likeness.File {
	out := make([]likeness.File, len(cs))
	for i, c := range cs {
		out[i] = likeness.File{Path: c.path, Data: c.e.Data}
	}
	return out
}
