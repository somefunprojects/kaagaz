package diffcore

import (
	"bytes"
	"fmt"
)

// Apply returns the result of applying hunks to src. Only the hunks' byte
// fields are used: each hunk replaces Old, found at BaseOff, with New.
// Hunks must be sorted and non-overlapping, and each Old must match src
// exactly; otherwise Apply returns an error and no result.
func Apply(src []byte, hunks []Hunk) ([]byte, error) {
	size := len(src)
	for _, h := range hunks {
		size += len(h.New) - len(h.Old)
	}
	out := make([]byte, 0, max(size, 0))
	err := apply(src, hunks, func(b []byte) error {
		out = append(out, b...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// apply streams the result of applying hunks to src through emit, which
// lets Verify compare the result with its expected bytes without building
// it. Apply and Verify thus share one implementation.
func apply(src []byte, hunks []Hunk, emit func([]byte) error) error {
	pos := 0
	for i, h := range hunks {
		switch {
		case h.BaseOff < pos:
			return fmt.Errorf("hunk %d at byte %d overlaps or precedes the previous hunk, which ends at byte %d", i, h.BaseOff, pos)
		case h.BaseOff > len(src) || len(h.Old) > len(src)-h.BaseOff: // no overflow: BaseOff >= 0
			return fmt.Errorf("hunk %d (%d bytes at byte %d) runs past the end of the %d-byte source", i, len(h.Old), h.BaseOff, len(src))
		}
		end := h.BaseOff + len(h.Old)
		if !bytes.Equal(src[h.BaseOff:end], h.Old) {
			return fmt.Errorf("hunk %d does not match the source at byte %d", i, h.BaseOff)
		}
		if err := emit(src[pos:h.BaseOff]); err != nil {
			return err
		}
		if err := emit(h.New); err != nil {
			return err
		}
		pos = end
	}
	return emit(src[pos:])
}

// Invert returns hunks that undo hunks: applying them to the target yields
// the base.
func Invert(hunks []Hunk) []Hunk {
	if hunks == nil {
		return nil
	}
	inv := make([]Hunk, len(hunks))
	for i, h := range hunks {
		inv[i] = Hunk{
			Base:      h.Target,
			Target:    h.Base,
			BaseOff:   h.TargetOff,
			TargetOff: h.BaseOff,
			Old:       h.New,
			New:       h.Old,
		}
		if h.Inner != nil {
			inv[i].Inner = make([]InnerEdit, len(h.Inner))
			for j, e := range h.Inner {
				inv[i].Inner[j] = InnerEdit{Base: e.Target, Target: e.Base}
			}
		}
	}
	return inv
}
