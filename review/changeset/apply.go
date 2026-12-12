package changeset

import (
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// ErrUnverifiable is wrapped by the errors of Apply and Verify when a change
// set holds paths that could not be read: their content is unknown.
var ErrUnverifiable = errors.New("unreadable files cannot be verified")

// ErrTorn is returned by Verify for a change set in which some path changed
// while it was scanned (ChangeSet.Torn).
var ErrTorn = errors.New("some paths changed while they were scanned; the change set may mix states")

// Apply applies the content changes (Kind.InTree) to the tree base (a map
// from path to entry) and returns the resulting tree; base is not modified.
// Each change checks what it expects to find, so a change applied to the
// wrong tree, a duplicated change or a missing one gives an error or a
// different tree, never a silent success. The order of changes does not
// matter: Apply applies them in phases (renames, which read the base;
// additions; content; modes; deletions). An Unreadable change makes Apply
// fail, since the target is unknown. Content that is not held (Data nil,
// Content Huge) is compared and carried by its SHA-256.
func Apply(base map[string]Entry, changes []*Change) (map[string]Entry, error) {
	out := maps.Clone(base)
	byKind := make(map[Kind][]*Change)
	for _, c := range changes {
		if c.Kind == KindUnreadable || c.Kind.InTree() {
			byKind[c.Kind] = append(byKind[c.Kind], c)
		}
	}
	if len(byKind[KindUnreadable]) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnverifiable, quote(byKind[KindUnreadable][0].Path))
	}
	renamed := make(map[string]bool)
	for _, c := range byKind[KindRename] {
		if _, ok := base[c.From]; !ok || renamed[c.From] {
			return nil, fmt.Errorf("rename %s: source missing or renamed twice", quote(c.From))
		}
		renamed[c.From] = true
		delete(out, c.From)
	}
	for _, c := range byKind[KindRename] {
		if _, ok := out[c.Path]; ok {
			return nil, fmt.Errorf("rename to %s: destination exists", quote(c.Path))
		}
		out[c.Path] = base[c.From]
	}
	for _, c := range append(slices.Clone(byKind[KindAdd]), byKind[KindIgnored]...) {
		if _, ok := out[c.Path]; ok {
			return nil, fmt.Errorf("%v %s: path exists", c.Kind, quote(c.Path))
		}
		if c.NewMode == ModeAbsent {
			return nil, fmt.Errorf("%v %s: no mode", c.Kind, quote(c.Path))
		}
		out[c.Path] = carried(c.NewMode, c.New, c.NewOID)
	}

	// Content: all hunks of a path at once, since their offsets refer to
	// the same original bytes.
	hunks := make(map[string][]diffcore.Hunk)
	for _, k := range []Kind{KindHunk, KindEOL, KindBOM} {
		for _, c := range byKind[k] {
			if len(c.Hunks) == 0 {
				return nil, fmt.Errorf("%v %s: no hunks", k, quote(c.Path))
			}
			hunks[c.Path] = append(hunks[c.Path], c.Hunks...)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(hunks)) {
		e, ok := out[p]
		if !ok {
			return nil, fmt.Errorf("hunks for %s: path missing", quote(p))
		}
		if e.Data == nil && e.size() > 0 {
			return nil, fmt.Errorf("hunks for %s: the content is not held", quote(p))
		}
		hs := hunks[p]
		slices.SortStableFunc(hs, func(a, b diffcore.Hunk) int { return cmp.Compare(a.BaseOff, b.BaseOff) })
		data, err := diffcore.Apply(e.Data, hs)
		if err != nil {
			return nil, fmt.Errorf("hunks for %s: %v", quote(p), err)
		}
		out[p] = Entry{Mode: e.Mode, Data: data}
	}
	for _, c := range byKind[KindReplace] {
		e, ok := out[c.Path]
		if !ok || !sameContent(e, c.Old, c.OldOID) {
			return nil, fmt.Errorf("replace %s: content does not match", quote(c.Path))
		}
		out[c.Path] = carried(e.Mode, c.New, c.NewOID)
	}
	for _, c := range byKind[KindMode] {
		e, ok := out[c.Path]
		if !ok || e.Mode != c.OldMode {
			return nil, fmt.Errorf("mode %s: expected %v", quote(c.Path), c.OldMode)
		}
		e.Mode = c.NewMode
		out[c.Path] = e
	}
	for _, c := range byKind[KindDelete] {
		e, ok := out[c.Path]
		if !ok || e.Mode != c.OldMode {
			return nil, fmt.Errorf("delete %s: path missing", quote(c.Path))
		}
		if c.Content == Text {
			if e.size() != 0 {
				return nil, fmt.Errorf("delete %s: content left", quote(c.Path))
			}
		} else if !sameContent(e, c.Old, c.OldOID) {
			return nil, fmt.Errorf("delete %s: content does not match", quote(c.Path))
		}
		delete(out, c.Path)
	}
	return out, nil
}

// carried is the entry a change creates: its bytes, or, when they are not
// held, the SHA-256 it names.
func carried(m Mode, data []byte, oid string) Entry {
	if data != nil || oid == "" {
		return Entry{Mode: m, Data: data}
	}
	var s Sum
	if b, err := hex.DecodeString(oid); err == nil && len(b) == len(s) {
		copy(s[:], b)
	}
	return Entry{Mode: m, Sum: s}
}

// sameContent reports whether e holds the content given as bytes, or, when
// they are not held, by SHA-256.
func sameContent(e Entry, data []byte, oid string) bool {
	switch {
	case data != nil:
		return e.sum() == SumOf(data)
	case oid != "":
		return e.sum().String() == oid
	}
	return e.size() == 0
}

// Verify checks the change set against the two manifests it was computed
// from, independently of how it was computed:
//
//   - every file change has at least one change, its two sides differ, and
//     its status agrees with them (I5);
//   - the hunks of every text file pass diffcore.Verify (I1-I4), and no
//     change is a no-op;
//   - applying all content changes to the base's content reproduces the
//     target's, byte for byte (or SHA-256 for content not held) and mode
//     for mode;
//   - every path at which the two manifests differ is mentioned by a
//     change, and every content path a change touches differs: the change
//     set is the manifests' difference, nothing more and nothing less.
//
// Unreadable paths cannot be checked; Verify then returns an error
// wrapping ErrUnverifiable, after checking everything else.
func (cs *ChangeSet) Verify() error {
	var errs []error
	fail := func(f *FileChange, format string, args ...any) {
		if len(errs) < 20 {
			errs = append(errs, fmt.Errorf("%s: %s", quote(f.Path()), fmt.Sprintf(format, args...)))
		}
	}
	skip := map[string]bool{}      // paths that cannot be verified
	mentioned := map[string]bool{} // paths some change names
	var changes []*Change
	for _, f := range cs.Files {
		if len(f.Changes) == 0 {
			fail(f, "no changes")
			continue
		}
		for i := range f.Changes {
			c := &f.Changes[i]
			mentioned[c.Path] = true
			if c.From != "" {
				mentioned[c.From] = true
			}
			switch c.Kind {
			case KindUnreadable:
				skip[c.Path] = true
			case KindNested, KindSpecial, KindUnexamined:
			default:
				changes = append(changes, c)
			}
		}
		mentioned[f.OldPath], mentioned[f.NewPath] = true, true
		switch f.Status {
		case Unreadable, WorktreeOnly:
			for _, c := range f.Changes {
				if c.Kind.InTree() {
					fail(f, "%v holds a %v change", f.Status, c.Kind)
				}
			}
			continue
		case Ignored:
			for _, c := range f.Changes {
				if c.Kind != KindIgnored {
					fail(f, "ignored entry holds a %v change", c.Kind)
				}
			}
			continue
		}
		verifyFile(f, fail)
	}
	base, target := map[string]Entry{}, map[string]Entry{}
	for p, e := range cs.base {
		if !skip[p] {
			base[p] = e
		}
	}
	for p, e := range cs.target {
		if !skip[p] {
			target[p] = e
		}
	}
	for p := range base {
		if t, ok := target[p]; ok && t.Mode == base[p].Mode && t.sum() == base[p].sum() {
			errs = append(errs, fmt.Errorf("%s: recorded as changed but equal in both trees", quote(p)))
		}
	}
	got, err := Apply(base, changes)
	if err != nil {
		errs = append(errs, fmt.Errorf("applying the changes to the base: %v", err))
	} else {
		errs = append(errs, diffTrees(got, target)...)
	}
	errs = append(errs, cs.verifyManifests(mentioned)...)
	if len(skip) > 0 {
		errs = append(errs, fmt.Errorf("%w: %d path(s)", ErrUnverifiable, len(skip)))
	}
	if cs.Torn {
		errs = append(errs, ErrTorn)
	}
	return errors.Join(errs...)
}

// verifyManifests checks that the change set names every path at which the
// manifests differ, and that the content it holds is the manifests'.
func (cs *ChangeSet) verifyManifests(mentioned map[string]bool) []error {
	if cs.baseM == nil || cs.targetM == nil {
		return []error{errors.New("the change set has no manifests")}
	}
	var errs []error
	add := func(format string, a ...any) {
		if len(errs) < 20 {
			errs = append(errs, fmt.Errorf(format, a...))
		}
	}
	unknown := unknownDirs(cs.baseM)
	for d := range unknownDirs(cs.targetM) {
		unknown[d] = true
	}
	unclaimed := map[string]bool{}
	for _, p := range cs.Unclaimed {
		unclaimed[p] = true
	}
	check := func(p string) {
		if underAny(unknown, p) != "" {
			return
		}
		b, hb := cs.baseM.Entries[p]
		t, ht := cs.targetM.Entries[p]
		if hb && ht && b.Same(t) {
			return
		}
		if unclaimed[p] && !hb && ht && t.Type == TypeRepoMeta {
			return
		}
		if !mentioned[p] {
			add("%s: the manifests differ here (%v -> %v) and no change mentions it", quote(p), b.Type, t.Type)
		}
	}
	for p := range cs.baseM.Entries {
		check(p)
	}
	for p := range cs.targetM.Entries {
		if _, ok := cs.baseM.Entries[p]; !ok {
			check(p)
		}
	}
	for p, e := range cs.base {
		if m, ok := cs.baseM.Entries[p]; !ok || m.Sum != e.sum() || m.Mode != e.Mode {
			add("%s: the base content the changes start from is not the base manifest's", quote(p))
		}
	}
	for p, e := range cs.target {
		if m, ok := cs.targetM.Entries[p]; !ok || m.Sum != e.sum() || m.Mode != e.Mode {
			add("%s: the target content the changes give is not the target manifest's", quote(p))
		}
	}
	return errs
}

// verifyFile checks one file change on its own.
func verifyFile(f *FileChange, fail func(*FileChange, string, ...any)) {
	oldIn, newIn := f.Old.Mode != ModeAbsent, f.New.Mode != ModeAbsent
	sameData := f.Old.sum() == f.New.sum()
	ok := true
	switch f.Status {
	case Added:
		ok = !oldIn && newIn && f.OldPath == "" && f.NewPath != ""
	case Deleted:
		ok = oldIn && !newIn && f.OldPath != "" && f.NewPath == ""
	case Modified:
		ok = oldIn && newIn && f.OldPath == f.NewPath && typeOf(f.Old.Mode) == typeOf(f.New.Mode) && !sameData
	case ModeChanged:
		ok = oldIn && newIn && f.OldPath == f.NewPath && f.Old.Mode != f.New.Mode && typeOf(f.Old.Mode) == typeOf(f.New.Mode) && sameData
	case TypeChanged:
		ok = oldIn && newIn && f.OldPath == f.NewPath && typeOf(f.Old.Mode) != typeOf(f.New.Mode)
	case Renamed, Copied:
		ok = oldIn && newIn && f.OldPath != "" && f.NewPath != "" && f.OldPath != f.NewPath
	default:
		ok = false
	}
	if !ok {
		fail(f, "status %v does not match its sides", f.Status)
	}

	var hunks []diffcore.Hunk
	for i := range f.Changes {
		c := &f.Changes[i]
		noop := false
		switch c.Kind {
		case KindMode:
			noop = c.OldMode == c.NewMode
		case KindReplace:
			noop = c.OldOID != "" && c.OldOID == c.NewOID
		case KindRename:
			noop = c.From == c.Path
		case KindHunk, KindEOL, KindBOM:
			hunks = append(hunks, c.Hunks...)
		}
		if noop {
			fail(f, "%v change is a no-op", c.Kind)
		}
	}
	if len(hunks) > 0 {
		slices.SortStableFunc(hunks, func(a, b diffcore.Hunk) int { return cmp.Compare(a.BaseOff, b.BaseOff) })
		var old, new []byte
		if f.Status != Added && f.Status != Copied {
			old = f.Old.Data
		}
		if f.Status != Deleted {
			new = f.New.Data
		}
		if err := diffcore.Verify(bytetext.New(old), bytetext.New(new), diffcore.Result{Hunks: Coalesce(hunks)}); err != nil {
			fail(f, "hunks: %v", err)
		}
	}
}

// Coalesce joins hunks (sorted by BaseOff) that touch on both sides into
// one, as diffcore made them before a splitter cut them at declaration
// boundaries (review/gounits, note 02 A8: "a split is still a valid diff").
// Applying the joined hunks gives the same bytes as applying the pieces;
// only diffcore's canonical form (no two hunks touch) needs them joined.
// Inner edits of joined pieces are dropped (they are display hints). Hunks
// that do not touch are returned as they are.
func Coalesce(hs []diffcore.Hunk) []diffcore.Hunk {
	out := make([]diffcore.Hunk, 0, len(hs))
	for _, h := range hs {
		if n := len(out); n > 0 {
			p := &out[n-1]
			if p.Base.End == h.Base.Start && p.Target.End == h.Target.Start &&
				p.BaseOff+len(p.Old) == h.BaseOff && p.TargetOff+len(p.New) == h.TargetOff {
				p.Base.End, p.Target.End = h.Base.End, h.Target.End
				p.Old = append(p.Old[:len(p.Old):len(p.Old)], h.Old...)
				p.New = append(p.New[:len(p.New):len(p.New)], h.New...)
				p.Inner = nil
				continue
			}
		}
		out = append(out, h)
	}
	return out
}

// diffTrees lists the differences between two trees.
func diffTrees(got, want map[string]Entry) []error {
	var errs []error
	for _, p := range slices.Sorted(maps.Keys(want)) {
		g, ok := got[p]
		w := want[p]
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("%s: missing after applying the changes", quote(p)))
		case g.Mode != w.Mode:
			errs = append(errs, fmt.Errorf("%s: mode %v after applying the changes, want %v", quote(p), g.Mode, w.Mode))
		case g.sum() != w.sum():
			errs = append(errs, fmt.Errorf("%s: content differs after applying the changes", quote(p)))
		}
	}
	for _, p := range slices.Sorted(maps.Keys(got)) {
		if _, ok := want[p]; !ok {
			errs = append(errs, fmt.Errorf("%s: present after applying the changes, absent in the target", quote(p)))
		}
	}
	return errs
}

// DiffTrees returns an error describing every difference between two trees,
// or nil if they are equal: same paths, modes and bytes.
func DiffTrees(got, want map[string]Entry) error { return errors.Join(diffTrees(got, want)...) }
