package embed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// R95: Close never saves. Tests written when it did now make the close a
// host makes: SaveAll, then Close; if Close still refuses, CloseDiscard
// (the host gives up on those files). r95Report is what the old Close
// reported, so each test keeps what it asserts.
type r95Report struct {
	unsaved []string // the files not saved (the old Unsaved after Done)
	unknown []string // of them, those with no answer (the old Unknown)
	err     error    // wraps ErrUnsaved naming them (the old Err), with Err's other words
}

func (r *rig) saveAllClose() r95Report {
	r.t.Helper()
	res, _ := r.ed.SaveAll(context.Background())
	var rep r95Report
	for _, x := range res {
		if x.Outcome != FileSaved {
			rep.unsaved = append(rep.unsaved, x.Path)
			if x.Outcome == FileUnknown || x.Outcome == FileTimedOut {
				rep.unknown = append(rep.unknown, x.Path)
			}
		}
	}
	slices.Sort(rep.unsaved)
	slices.Sort(rep.unknown)
	closeErr := r.ed.Close()
	if closeErr != nil {
		for _, f := range r.ed.Unsaved() { // not clean after SaveAll: the old Close would have lost them
			if !slices.Contains(rep.unsaved, f) {
				rep.unsaved = append(rep.unsaved, f)
			}
		}
		slices.Sort(rep.unsaved)
		r.ed.CloseDiscard()
	}
	<-r.ed.Done()
	rep.err = r.ed.Err()
	if len(rep.unsaved) > 0 {
		rep.err = errors.Join(rep.err, fmt.Errorf("%w: %s", ErrUnsaved, strings.Join(rep.unsaved, ", ")))
	}
	return rep
}

// r95Close closes ed as Close did before R95 (it saved): Close; if a file
// is not clean, SaveAll, then Close; whatever is still not clean is
// dropped (CloseDiscard), as the old Close lost it. A test's own end.
func r95Close(ed *Editor) {
	if ed.Close() == nil {
		return
	}
	ed.SaveAll(context.Background())
	if ed.Close() != nil {
		ed.CloseDiscard()
	}
}
