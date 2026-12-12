// Package ledger is the review Ledger: the truth a review is checked
// against. It holds every change of a change set as an atom with a stable
// content fingerprint and groups atoms into review units. Review marks are
// kept by review/reviewdoc, keyed by content, not here (the ledger's own
// mark states, their state file and carry-over left with cmd/dtreview on
// 2026-11-24; review/DECISIONS.md).
//
// Views may reorder and annotate the Ledger's units but never drop or rewrite
// an atom. The invariants this package holds, numbered as in
// notes/design/02-diff-review.md (A9), are:
//
//	I5   every changed file has an atom, every file with atoms differs
//	     (checked by changeset.ChangeSet.Verify)
//	I6   partition: each atom belongs to exactly one unit; units cover all
//	     (checked by CheckPartition)
//
// For now a unit is one atom: a hunk, or one meta change. Symbol-level units
// (all hunks of one function) come with the syntax layer; the types already
// allow units of several atoms.
package ledger

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// AtomID is the fingerprint of an atom: a full SHA-256 (ruling R22.4).
type AtomID [32]byte

// UnitID is the fingerprint of a unit: a full SHA-256 (ruling R22.4).
type UnitID [32]byte

func (id AtomID) String() string { return hex.EncodeToString(id[:]) }
func (id UnitID) String() string { return hex.EncodeToString(id[:]) }

// Atom is one change of the change set: the unit of truth and coverage.
type Atom struct {
	ID     AtomID
	File   *changeset.FileChange
	Change *changeset.Change
}

// Unit is a group of atoms reviewed together.
type Unit struct {
	ID    UnitID
	File  *changeset.FileChange
	Atoms []AtomID
}

// Ledger holds the atoms and units of one change set, in file order.
type Ledger struct {
	ChangeSet *changeset.ChangeSet
	Atoms     []Atom
	Units     []Unit

	atomIndex map[AtomID]int
	unitIndex map[UnitID]int
}

// Build builds the Ledger of a change set. It returns an error only if two
// atoms or units would have the same fingerprint, which would be a bug.
func Build(cs *changeset.ChangeSet) (*Ledger, error) {
	l := &Ledger{ChangeSet: cs, atomIndex: map[AtomID]int{}, unitIndex: map[UnitID]int{}}
	for _, f := range cs.Files {
		var ids []AtomID
		for i := range f.Changes {
			a := Atom{ID: Fingerprint(f, &f.Changes[i]), File: f, Change: &f.Changes[i]}
			if _, dup := l.atomIndex[a.ID]; dup {
				return nil, fmt.Errorf("ledger: two atoms with fingerprint %v in %q", a.ID, f.Path())
			}
			l.atomIndex[a.ID] = len(l.Atoms)
			l.Atoms = append(l.Atoms, a)
			ids = append(ids, a.ID)
		}
		// One unit per atom, or one for the whole file change when it asks
		// to be reviewed as a group (an ignored directory, a nested
		// repository, or a deleted file: R117): any change to any of its
		// atoms changes the unit.
		groups := [][]AtomID{ids}
		switch {
		case f.Grouped || f.Status == changeset.Deleted:
		case f.Units != nil:
			// A splitter's partition (review/gounits): one unit per
			// declaration. It must cover every change exactly once.
			groups = nil
			seen := make([]bool, len(ids))
			for _, u := range f.Units {
				var g []AtomID
				for _, i := range u {
					if i < 0 || i >= len(ids) || seen[i] {
						return nil, fmt.Errorf("ledger: the units of %q are not a partition of its changes", f.Path())
					}
					seen[i] = true
					g = append(g, ids[i])
				}
				groups = append(groups, g)
			}
			for _, s := range seen {
				if !s {
					return nil, fmt.Errorf("ledger: the units of %q leave a change out", f.Path())
				}
			}
		default:
			groups = nil
			for _, id := range ids {
				groups = append(groups, []AtomID{id})
			}
		}
		for _, g := range groups {
			if len(g) == 0 {
				continue
			}
			u := Unit{ID: unitID(g), File: f, Atoms: g}
			if _, dup := l.unitIndex[u.ID]; dup {
				return nil, fmt.Errorf("ledger: two units with fingerprint %v in %q", u.ID, f.Path())
			}
			l.unitIndex[u.ID] = len(l.Units)
			l.Units = append(l.Units, u)
		}
	}
	return l, nil
}

// Atom returns the atom with the given id.
func (l *Ledger) Atom(id AtomID) (*Atom, bool) {
	i, ok := l.atomIndex[id]
	if !ok || i >= len(l.Atoms) || l.Atoms[i].ID != id {
		return nil, false
	}
	return &l.Atoms[i], true
}

// Unit returns the unit with the given id.
func (l *Ledger) Unit(id UnitID) (*Unit, bool) {
	i, ok := l.unitIndex[id]
	if !ok || i >= len(l.Units) || l.Units[i].ID != id {
		return nil, false
	}
	return &l.Units[i], true
}

// Fingerprint returns the fingerprint of change c of file f. It hashes
// everything that defines the change, and nothing that does not:
//
//   - the file's base and target paths and the change's kind;
//   - modes, content kind, rename source, the bytes replaced, added or
//     deleted;
//   - for hunks, their old and new bytes and the byte offset of the old
//     bytes in the base file.
//
// Why an unreadable file could not be read is left out: the atom stands for
// "this path, contents unknown", whatever the error says on this machine.
// Target line numbers are left out, so an atom keeps its fingerprint when
// edits elsewhere shift it. The base offset is kept: the base of a review is
// fixed, so it never shifts, and it tells apart identical edits at different
// places (two equal lines inserted in two functions), which content alone
// cannot. Inner edits (display hints) and rename similarity (a presentation
// score) are left out.
func Fingerprint(f *changeset.FileChange, c *changeset.Change) AtomID {
	h := sha256.New()
	w := func(b []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	num := func(v uint64) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], v)
		h.Write(n[:])
	}
	w([]byte("kaagaz atom v2"))
	w([]byte(f.OldPath))
	w([]byte(f.NewPath))
	num(uint64(c.Kind))
	w([]byte(c.Path))
	w([]byte(c.From))
	num(uint64(c.OldMode))
	num(uint64(c.NewMode))
	num(uint64(c.Content))
	w(c.Old)
	w(c.New)
	if c.Kind != changeset.KindUnreadable {
		// Why a file could not be read is not part of what changed.
		w([]byte(c.Detail))
	}
	// Changes outside git's view may carry their bytes only by id.
	w([]byte(c.OldOID))
	w([]byte(c.NewOID))
	w([]byte(c.Rule))
	num(uint64(len(c.Hunks)))
	for _, hk := range c.Hunks {
		num(uint64(hk.BaseOff))
		w(hk.Old)
		w(hk.New)
	}
	var id AtomID
	copy(id[:], h.Sum(nil))
	return id
}

// unitID returns the fingerprint of a unit made of the given atoms, in
// order: it changes exactly when an atom's fingerprint does.
func unitID(atoms []AtomID) UnitID {
	h := sha256.New()
	h.Write([]byte("kaagaz unit v2\x00"))
	for _, a := range atoms {
		h.Write(a[:])
	}
	var id UnitID
	copy(id[:], h.Sum(nil))
	return id
}

// CheckPartition checks I6: every change of the change set is exactly one
// atom, with the fingerprint its content gives; every atom belongs to
// exactly one unit; every unit has atoms, all of one file, and the
// fingerprint they give; and units and atoms are indexed consistently.
func (l *Ledger) CheckPartition() error {
	var errs []error
	fail := func(format string, args ...any) {
		if len(errs) < 20 {
			errs = append(errs, fmt.Errorf(format, args...))
		}
	}
	changes := l.ChangeSet.Changes()
	if len(changes) != len(l.Atoms) {
		fail("%d changes but %d atoms", len(changes), len(l.Atoms))
	}
	for i := range min(len(changes), len(l.Atoms)) {
		a := &l.Atoms[i]
		if a.Change != changes[i] {
			fail("atom %d is not change %d of the change set", i, i)
		}
		if id := Fingerprint(a.File, a.Change); id != a.ID {
			fail("atom %v: fingerprint of its content is %v", a.ID, id)
		}
	}
	if len(l.atomIndex) != len(l.Atoms) {
		fail("atom index has %d entries for %d atoms", len(l.atomIndex), len(l.Atoms))
	}
	for i, a := range l.Atoms {
		if j, ok := l.atomIndex[a.ID]; !ok || j != i {
			fail("atom %v is not indexed at %d", a.ID, i)
		}
	}
	owner := make(map[AtomID]UnitID)
	if len(l.unitIndex) != len(l.Units) {
		fail("unit index has %d entries for %d units", len(l.unitIndex), len(l.Units))
	}
	for i, u := range l.Units {
		if j, ok := l.unitIndex[u.ID]; !ok || j != i {
			fail("unit %v is not indexed at %d", u.ID, i)
		}
		if len(u.Atoms) == 0 {
			fail("unit %v has no atoms", u.ID)
		}
		if id := unitID(u.Atoms); id != u.ID {
			fail("unit %v: fingerprint of its atoms is %v", u.ID, id)
		}
		for _, aid := range u.Atoms {
			a, ok := l.Atom(aid)
			switch {
			case !ok:
				fail("unit %v holds unknown atom %v", u.ID, aid)
			case a.File != u.File:
				fail("unit %v holds atom %v of another file", u.ID, aid)
			}
			if prev, dup := owner[aid]; dup {
				fail("atom %v is in units %v and %v", aid, prev, u.ID)
			}
			owner[aid] = u.ID
		}
	}
	for _, a := range l.Atoms {
		if _, ok := owner[a.ID]; !ok {
			fail("atom %v is in no unit", a.ID)
		}
	}
	return errors.Join(errs...)
}
