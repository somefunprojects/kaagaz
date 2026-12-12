package reviewdoc

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// coverage is the review's one run-time check (ruling R81): every change of
// the change set is in exactly one item that a row of the document holds,
// with the change's own bytes, and no item holds anything else. Nothing
// else is checked at run time: a file that cannot be read is its own item
// ("cannot be marked"), never a failure here. It reports what fails, at most 20
// things; nil when everything holds. A failure is one warning line in the
// review and blocks nothing (ruling R55).
//
// It is not a second implementation of the builder: how items are drawn,
// what a mark binds to and how text is escaped are held by plain tests and
// property tests (zz_r81n_bytes_test.go, ui/zz_r81n_pane_test.go), not
// checked here.
func coverage(d *Doc) error {
	var errs []error
	fail := func(format string, args ...any) {
		if len(errs) < 20 {
			errs = append(errs, fmt.Errorf(format, args...))
		}
	}
	if d.Ledger == nil || d.Ledger.ChangeSet == nil {
		return errors.New("no change set")
	}
	// what the rows hold, by atom
	held := map[ledger.AtomID][]*Excerpt{}
	hold := func(it *Item) {
		if it == nil {
			return
		}
		for i := range it.Excerpts {
			held[it.Excerpts[i].Atom] = append(held[it.Excerpts[i].Atom], &it.Excerpts[i])
		}
	}
	for _, r := range d.Rows {
		switch r := r.(type) {
		case *ItemRow:
			hold(r.Item)
		case *Placeholder:
			for _, it := range r.Items {
				hold(it)
			}
		}
	}
	for _, f := range d.Ledger.ChangeSet.Files {
		for i := range f.Changes {
			c := &f.Changes[i]
			id := ledger.Fingerprint(f, c)
			ex := held[id]
			delete(held, id)
			if len(ex) != 1 {
				fail("change %d of %s is in %d items, want 1", i, token(f.Path()), len(ex))
				continue
			}
			var old, neu, wantOld, wantNew bytes.Buffer
			wantOld.Write(c.Old)
			wantNew.Write(c.New)
			for _, h := range c.Hunks {
				wantOld.Write(h.Old)
				wantNew.Write(h.New)
			}
			for _, p := range ex[0].Parts {
				old.Write(p.Old)
				neu.Write(p.New)
			}
			if !bytes.Equal(old.Bytes(), wantOld.Bytes()) || !bytes.Equal(neu.Bytes(), wantNew.Bytes()) {
				fail("change %d of %s: its item does not hold its bytes", i, token(f.Path()))
			}
		}
	}
	if n := len(held); n > 0 {
		fail("%d items hold something that is no change", n)
	}
	return errors.Join(errs...)
}

// progressOf counts the document's items by state and its marks.
func progressOf(d *Doc) Progress {
	p, _ := countProgress(d)
	return p
}

// counted: item it is in Total and in every "of M" count (a section's
// head, a lane's bar). The .git internals row and a row not examined (an
// untracked nested repository, a stray .git) are shown and outside them.
func counted(it *Item) bool { return it.Counted() }

// Counted reports whether the item is in Total and every "of M" count: not
// the .git internals row, not a row not examined.
func (it *Item) Counted() bool {
	return it.Unmarkable != claim.Internals && it.Unmarkable != claim.NotExamined
}

// outside adds an item outside Total to its own count (sign 1) or takes
// it out (-1).
func (p *Progress) outside(it *Item, sign int) {
	if it.Unmarkable == claim.Internals {
		p.Internals += sign
	} else {
		p.NotExamined += sign
	}
}

// countProgress is progressOf, and how many items a mark applies to.
func countProgress(d *Doc) (p Progress, applies int) {
	p = Progress{Complete: d.coverErr == nil}
	if d.Ledger != nil && d.Ledger.ChangeSet != nil {
		p.Torn = d.Ledger.ChangeSet.Torn
	}
	for _, it := range d.Items {
		if it == nil {
			continue
		}
		if !counted(it) {
			p.outside(it, 1)
			continue
		}
		p.Total++
		switch it.State {
		case Reviewed:
			p.Reviewed++
			applies++
		case Lapsed:
			p.LapsedItems++
		case Unmarkable:
			p.Unmarkable++
		default:
			p.Unreviewed++
		}
	}
	p.Lapsed = len(d.Marks) - applies
	p.LapsedListed = len(d.Orphans)
	p.LapsedOnItems = p.Lapsed - p.LapsedListed
	return p, applies
}
