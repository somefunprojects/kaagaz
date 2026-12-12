package diffcore

import (
	"bytes"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// Verify checks that r is an exact diff from base to target: invariants I1
// to I4 from the package documentation. It also checks that r is canonical,
// so that equal inputs have one accepted representation:
//
//   - no hunk is empty or a no-op (Old == New);
//   - no modification starts or ends with a byte-equal pair of lines, which
//     would belong in the unchanged gap;
//   - hunks are separated by at least one unchanged line (adjacent hunks
//     are one hunk);
//   - inner edits are non-empty, separated by unchanged bytes, and never
//     split a valid UTF-8 sequence.
//
// Verify never panics, whatever the hunks contain. It runs in time linear
// in the sizes of the texts and allocates only for the inverted hunk list.
// Diff calls it on every result; it is exported for callers that build or
// transform hunks themselves.
func Verify(base, target *bytetext.Text, r Result) error {
	if err := checkLayout(base, target, r.Hunks); err != nil {
		return fmt.Errorf("diffcore: I3: %w", err)
	}
	if err := applyEquals(base.Bytes(), r.Hunks, target.Bytes()); err != nil {
		return fmt.Errorf("diffcore: I1: Apply(base, hunks) != target: %w", err)
	}
	if err := applyEquals(target.Bytes(), Invert(r.Hunks), base.Bytes()); err != nil {
		return fmt.Errorf("diffcore: I2: Apply(target, Invert(hunks)) != base: %w", err)
	}
	for i, h := range r.Hunks {
		if err := checkInner(h); err != nil {
			return fmt.Errorf("diffcore: I4: hunk %d: %w", i, err)
		}
	}
	return nil
}

// checkLayout checks I3 and that each hunk's line ranges, offsets and byte
// lengths agree with the texts.
func checkLayout(base, target *bytetext.Text, hunks []Hunk) error {
	var prev Hunk // a zero hunk before the first: both gaps start at line 0
	for i, h := range hunks {
		switch {
		case !validRange(h.Base, base.Lines()) || !validRange(h.Target, target.Lines()):
			return fmt.Errorf("hunk %d has line ranges %v, %v outside the texts (%d, %d lines)",
				i, h.Base, h.Target, base.Lines(), target.Lines())
		case h.Base.Len() == 0 && h.Target.Len() == 0:
			return fmt.Errorf("hunk %d is empty", i)
		case h.Base.Start < prev.Base.End || h.Target.Start < prev.Target.End:
			return fmt.Errorf("hunk %d is out of order or overlaps hunk %d", i, i-1)
		case i > 0 && h.Base.Start == prev.Base.End && h.Target.Start == prev.Target.End:
			return fmt.Errorf("hunk %d touches hunk %d; they should be one hunk", i, i-1)
		case h.BaseOff != base.LineStart(h.Base.Start) || len(h.Old) != base.Span(h.Base).Len() ||
			h.TargetOff != target.LineStart(h.Target.Start) || len(h.New) != target.Span(h.Target).Len():
			return fmt.Errorf("hunk %d bytes (%d+%d, %d+%d) do not cover its lines %v, %v",
				i, h.BaseOff, len(h.Old), h.TargetOff, len(h.New), h.Base, h.Target)
		case bytes.Equal(h.Old, h.New):
			return fmt.Errorf("hunk %d changes nothing", i)
		case h.Kind() == Modify && (bytes.Equal(base.Line(h.Base.Start), target.Line(h.Target.Start)) ||
			bytes.Equal(base.Line(h.Base.End-1), target.Line(h.Target.End-1))):
			return fmt.Errorf("hunk %d starts or ends with an unchanged line", i)
		}
		if err := checkGap(base, target, prev, h); err != nil {
			return fmt.Errorf("before hunk %d: %w", i, err)
		}
		prev = h
	}
	end := Hunk{
		Base:   bytetext.LineRange{Start: base.Lines(), End: base.Lines()},
		Target: bytetext.LineRange{Start: target.Lines(), End: target.Lines()},
	}
	if err := checkGap(base, target, prev, end); err != nil {
		return fmt.Errorf("after the last hunk: %w", err)
	}
	return nil
}

func validRange(r bytetext.LineRange, lines int) bool {
	return 0 <= r.Start && r.Start <= r.End && r.End <= lines
}

// checkGap checks that the unchanged lines between hunks a and b have the
// same count and the same bytes on both sides.
func checkGap(base, target *bytetext.Text, a, b Hunk) error {
	bg := bytetext.LineRange{Start: a.Base.End, End: b.Base.Start}
	tg := bytetext.LineRange{Start: a.Target.End, End: b.Target.Start}
	if bg.Len() != tg.Len() {
		return fmt.Errorf("unchanged gap has %d base lines but %d target lines", bg.Len(), tg.Len())
	}
	if !bytes.Equal(base.Slice(bg), target.Slice(tg)) {
		return fmt.Errorf("unchanged gap at base lines %v differs from target lines %v", bg, tg)
	}
	return nil
}

// applyEquals checks that applying hunks to src yields want, without
// building the result.
func applyEquals(src []byte, hunks []Hunk, want []byte) error {
	off := 0
	err := apply(src, hunks, func(b []byte) error {
		if len(b) > len(want)-off || !bytes.Equal(b, want[off:off+len(b)]) {
			return fmt.Errorf("result differs from expected at or after byte %d", off)
		}
		off += len(b)
		return nil
	})
	if err == nil && off != len(want) {
		err = fmt.Errorf("result has %d bytes, want %d", off, len(want))
	}
	return err
}

// checkInner checks I4 for one hunk: its inner edits are sorted, non-empty,
// non-overlapping and inside the hunk, and applying them to Old (taking the
// replacement bytes from New) yields New.
func checkInner(h Hunk) error {
	if len(h.Inner) == 0 {
		return nil
	}
	if h.Kind() != Modify {
		return fmt.Errorf("%s hunk has inner edits", h.Kind())
	}
	var a, b int // ends of the previous edit
	for j, e := range h.Inner {
		switch {
		case e.Base.Start < a || e.Base.End < e.Base.Start || e.Base.End > len(h.Old) ||
			e.Target.Start < b || e.Target.End < e.Target.Start || e.Target.End > len(h.New):
			return fmt.Errorf("inner edit %d %v is out of order or outside the hunk", j, e)
		case e.Base.Len() == 0 && e.Target.Len() == 0:
			return fmt.Errorf("inner edit %d is empty", j)
		case j > 0 && e.Base.Start == a && e.Target.Start == b:
			return fmt.Errorf("inner edit %d touches edit %d; they should be one edit", j, j-1)
		case splitsRune(h.Old, e.Base.Start) || splitsRune(h.Old, e.Base.End) ||
			splitsRune(h.New, e.Target.Start) || splitsRune(h.New, e.Target.End):
			return fmt.Errorf("inner edit %d splits a UTF-8 sequence", j)
		case !bytes.Equal(h.Old[a:e.Base.Start], h.New[b:e.Target.Start]):
			return fmt.Errorf("unchanged bytes before inner edit %d differ", j)
		}
		a, b = e.Base.End, e.Target.End
	}
	if !bytes.Equal(h.Old[a:], h.New[b:]) {
		return errors.New("unchanged bytes after the last inner edit differ")
	}
	return nil
}

// splitsRune reports whether offset off of b falls strictly inside a valid
// UTF-8 encoding. Bytes of invalid sequences are each their own unit.
func splitsRune(b []byte, off int) bool {
	for k := 1; k < utf8.UTFMax && k <= off; k++ {
		r, n := utf8.DecodeRune(b[off-k:])
		if n > k && (r != utf8.RuneError || n > 1) {
			return true
		}
	}
	return false
}
