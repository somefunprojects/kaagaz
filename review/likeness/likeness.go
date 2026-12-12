// Package likeness scores how alike two text files are by their lines, and
// pairs deleted files with new ones by that score: the review's rename
// detection beyond exact blob ids (R117 B; moved out of review/changeset
// so that it stands alone).
package likeness

import (
	"bytes"
	"cmp"
	"context"
	"hash/fnv"
	"path"
	"slices"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

const (
	// Threshold is the least score that pairs, in percent.
	Threshold = 50
	// MaxPairs bounds the deleted × new pairs scored: beyond it nothing is
	// paired by likeness (as git's diff.renameLimit).
	MaxPairs = 1 << 20
)

// Sig is a multiset of a text file's lines.
type Sig struct {
	size  int
	lines map[uint64]lineStat
}

type lineStat struct{ count, len int }

// New returns the signature of data, or nil when data is not text that
// takes part (over huge bytes, or a NUL in its first 8000 bytes). With
// stripCR a line's CR before its LF does not count, so a file whose line
// ends turned from LF to CRLF is alike its old self.
func New(data []byte, huge int, stripCR bool) *Sig {
	if len(data) > huge || bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return nil
	}
	t := bytetext.New(data)
	s := &Sig{lines: make(map[uint64]lineStat, t.Lines())}
	h := fnv.New64a()
	for i := range t.Lines() {
		l := t.Line(i)
		if stripCR && bytes.HasSuffix(l, []byte("\r\n")) {
			l = append(l[:len(l)-2:len(l)-2], '\n')
		}
		h.Reset()
		h.Write(l)
		k := h.Sum64()
		st := s.lines[k]
		st.count++
		st.len = len(l)
		s.lines[k] = st
		s.size += len(l)
	}
	return s
}

// Score is the percentage of bytes a and b share as whole lines, relative
// to the larger, at most 99 (100 is for identical blobs, found by id). It
// is 0 early when the sizes alone rule out threshold.
func Score(a, b *Sig, threshold int) int {
	if a == nil || b == nil {
		return 0
	}
	small, large := a.size, b.size
	if small > large {
		small, large = large, small
	}
	if large == 0 || small*100 < threshold*large {
		return 0
	}
	x, y := a.lines, b.lines
	if len(x) > len(y) {
		x, y = y, x
	}
	common := 0
	for k, s := range x {
		if t, ok := y[k]; ok {
			common += min(s.count, t.count) * s.len
		}
	}
	return min(common*100/large, 99)
}

// File is a candidate: its path and bytes (nil: not held, never paired).
type File struct {
	Path string
	Data []byte
}

// Pair is a deleted file From paired with a new file To.
type Pair struct {
	From, To string
	Score    int
}

// Pairs pairs srcs with dsts, best score first, then the same base name,
// then by path; each file at most once. The same input gives the same
// pairs whatever its order. over: more than MaxPairs, nothing scored.
func Pairs(ctx context.Context, srcs, dsts []File, huge int, stripCR bool) (out []Pair, over bool, err error) {
	if len(srcs)*len(dsts) > MaxPairs {
		return nil, true, nil
	}
	srcs = slices.SortedFunc(slices.Values(srcs), func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	dsts = slices.SortedFunc(slices.Values(dsts), func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	sig := func(f File) *Sig {
		if f.Data == nil {
			return nil
		}
		return New(f.Data, huge, stripCR)
	}
	ss := make([]*Sig, len(srcs))
	for i := range srcs {
		ss[i] = sig(srcs[i])
	}
	type scored struct {
		i, j, score int
		sameBase    bool
	}
	var cands []scored
	for j := range dsts {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		ds := sig(dsts[j])
		if ds == nil {
			continue
		}
		for i := range srcs {
			if sc := Score(ss[i], ds, Threshold); sc >= Threshold {
				cands = append(cands, scored{i, j, sc, path.Base(srcs[i].Path) == path.Base(dsts[j].Path)})
			}
		}
	}
	slices.SortFunc(cands, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.score, a.score), boolOrder(a.sameBase, b.sameBase),
			cmp.Compare(dsts[a.j].Path, dsts[b.j].Path), cmp.Compare(srcs[a.i].Path, srcs[b.i].Path))
	})
	usedSrc, usedDst := make([]bool, len(srcs)), make([]bool, len(dsts))
	for _, c := range cands {
		if !usedSrc[c.i] && !usedDst[c.j] {
			usedSrc[c.i], usedDst[c.j] = true, true
			out = append(out, Pair{srcs[c.i].Path, dsts[c.j].Path, c.score})
		}
	}
	return out, false, nil
}

func boolOrder(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}
