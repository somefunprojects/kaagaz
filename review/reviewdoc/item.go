package reviewdoc

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"strings"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// ContentID identifies an item by its content: see P3 in the package
// documentation. Two items have the same id iff they show the same change
// of the same base.
type ContentID [32]byte

func (c ContentID) String() string { return hex.EncodeToString(c[:]) }

// ParseContentID parses the 64-digit hex form of a content id.
func ParseContentID(s string) (ContentID, error) {
	var c ContentID
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != len(c) {
		return c, fmt.Errorf("reviewdoc: %q is not a content id", s)
	}
	copy(c[:], b)
	return c, nil
}

// Digest is a SHA-256 of one side's bytes of an item (see Item.Old).
type Digest [32]byte

func (d Digest) String() string { return hex.EncodeToString(d[:]) }

// Part is one run of old bytes replaced by new bytes.
type Part struct {
	// Lines is set for a line hunk of a text file: Old and New are whole
	// lines, BaseOff is the byte offset of Old in the base file and
	// BaseLine its 0-based first line. Otherwise Old and New are the whole
	// content the change replaces, and BaseOff and BaseLine are 0.
	Lines    bool
	BaseOff  int
	BaseLine int
	// TargetOff and TargetLine are, for a line hunk, the byte offset of New
	// in the target file and its 0-based first line; 0 otherwise. They are
	// annotation: not part of the ContentID (where a hunk lands depends on
	// the file's other hunks, which may be in other items), so a mark never
	// depends on them. Check compares them with the change set.
	TargetOff, TargetLine int
	// Old and New alias the change set's bytes. They must not be modified.
	Old, New []byte
}

// Excerpt is everything one atom of the ledger changes: its identity in the
// ledger and the facts and bytes of the change it stands for.
type Excerpt struct {
	// Atom is the excerpt's stable identity: the ledger's fingerprint.
	Atom             ledger.AtomID
	Kind             changeset.Kind
	Path, From       string
	OldMode, NewMode changeset.Mode
	Content          changeset.Content
	Detail, Rule     string
	OldOID, NewOID   string
	// Parts holds one part per hunk (several for a whole-file line-ending
	// change), or one part for replaced, added or deleted bytes that are
	// not shown as lines, or none when the change carries no bytes.
	Parts []Part
	// OldKind and NewKind are the change set's kind of each side an
	// addition, deletion or replacement of binary content carries
	// (changeset.KindOf of the file's entries; Content is the more opaque
	// of the two), 0 for a side it does not carry or an excerpt built
	// without its file. Annotation: derived from the bytes, not hashed.
	OldKind, NewKind changeset.Content
}

// BinarySide reports whether the old (or new) side of the excerpt is
// binary: the one rule of the review for it (ruling R81a). Only an excerpt
// the change set calls binary, or huge with one side not held (Content),
// has a binary side, and of its
// sides only one the change set calls binary on its own (OldKind,
// NewKind); a symlink's target never is. An excerpt built without its
// file judges a side's bytes by the change set's rule (changeset.IsBinary).
// A binary side is shown in the pane as one row (Item.BinaryFacts), never
// byte by byte.
func (e *Excerpt) BinarySide(old bool) bool {
	if e.Content != changeset.Binary && e.Content != changeset.Huge { // Huge: one side over HugeBytes, the other may be binary
		return false
	}
	k := e.NewKind
	if old {
		k = e.OldKind
	}
	if k != 0 {
		return k == changeset.Binary
	}
	for _, pt := range e.Parts {
		b := pt.New
		if old {
			b = pt.Old
		}
		if !pt.Lines && len(b) > 0 && changeset.IsBinary(b) {
			return true
		}
	}
	return false
}

// sideKinds sets ex's OldKind and NewKind from the file it is a change of.
func sideKinds(ex *Excerpt, f *changeset.FileChange) {
	if ex.Content != changeset.Binary && ex.Content != changeset.Huge || len(ex.Parts) == 0 {
		return
	}
	switch ex.Kind {
	case changeset.KindAdd:
		ex.NewKind = changeset.KindOf(f.New)
	case changeset.KindDelete:
		ex.OldKind = changeset.KindOf(f.Old)
	case changeset.KindReplace:
		ex.OldKind, ex.NewKind = changeset.KindOf(f.Old), changeset.KindOf(f.New)
	}
}

// State is the mark state of an item.
type State uint8

const (
	// Unreviewed: no mark applies.
	Unreviewed State = iota
	// Reviewed: a stored mark binds to exactly this content.
	Reviewed
	// Lapsed: not reviewed, and a mark recorded at this place was for
	// different content (Item.Lapsed).
	Lapsed
	// Unmarkable: the content is unknown (unreadable, unexamined, or not
	// held: over the change set's size bound), or is repository internals
	// (.git, not reviewed content), so it cannot be marked (Item.Unmarkable
	// says why).
	Unmarkable
)

func (s State) String() string {
	switch s {
	case Unreviewed:
		return "unreviewed"
	case Reviewed:
		return "reviewed"
	case Lapsed:
		return "lapsed"
	case Unmarkable:
		return "cannot be marked"
	}
	return fmt.Sprintf("State(%d)", uint8(s))
}

// Header is what an item shows above its excerpts besides its content. It
// is annotation: derived, and not part of the ContentID.
type Header struct {
	// Title is the path, or "old → new" for a rename or copy.
	Title      string
	Status     changeset.Status
	Labels     []string
	Note       string
	Similarity int
	// Coarse is set when the file's line diff ran out of budget.
	Coarse bool
}

// Item is one entry of the review document: one ledger unit.
type Item struct {
	// Content, Old and New are what a mark binds to (P3).
	Content  ContentID
	Old, New Digest

	Unit             ledger.UnitID
	Atoms            []ledger.AtomID
	OldPath, NewPath string
	Excerpts         []Excerpt
	Header           Header

	// Tags are labels for filtering ("test file", "documentation",
	// "binary", ...). A tag never places an item.
	Tags []string

	// Decls are the Go declarations the item's hunks are in, base side
	// first ("func (T) Parse", "type Config", "package"): one item is one
	// top-level declaration unless a hunk could not be cut between two
	// (review/gounits). Nil for files that are not Go or did not parse.
	// Annotation: not hashed.
	Decls []string
	// Head is the Go declaration's signature line as code (new side, or
	// base side when deleted) when the item is one ungrouped Go declaration;
	// "" otherwise (non-Go, unparsed, grouped blocks, package/import).
	// Annotation: not hashed.
	Head string
	// Flow is what those declarations declare, call and mention, for the
	// call order (CallOrder); nil where Decls is. Annotation: not hashed.
	Flow *gounits.Flow
	// Task is how the item relates to the stated task, when Options.Task
	// or Options.Summary was given; nil otherwise. Annotation.
	Task *TaskLink

	Lane    Lane
	Reasons []Reason
	// Score orders file groups within a lane: the sum of the reasons'
	// points.
	Score int

	// Unmarkable is "" for an item that can be marked, else the reason.
	Unmarkable string
	State      State
	// Mark is the mark that makes the item Reviewed.
	Mark *Mark
	// Lapsed are marks recorded at this place for other content. They are
	// shown here only while the item is not Reviewed.
	Lapsed []Mark
	// ChangedNow is set only on LapsedNow's copies: ticked, and changed since loaded.
	ChangedNow bool

	// seq is the item's position in the ledger's unit order.
	seq int
	// file is the ledger unit's file change (BaseFile).
	file *changeset.FileChange
}

// Place is where an item is in the base, kept with a mark only to show a
// lapsed mark next to what replaced its item. It never decides whether a
// mark applies.
type Place struct {
	OldPath, NewPath string
	Kind             changeset.Kind
	// Hunks is set when the item has line hunks; Start and End are then
	// the base byte range they span.
	Hunks      bool
	Start, End int
}

func (it *Item) place() Place {
	p := Place{OldPath: it.OldPath, NewPath: it.NewPath}
	if len(it.Excerpts) > 0 {
		p.Kind = it.Excerpts[0].Kind
	}
	first := true
	for _, e := range it.Excerpts {
		for _, pt := range e.Parts {
			if !pt.Lines {
				continue
			}
			s, end := pt.BaseOff, pt.BaseOff+len(pt.Old)
			if first || s < p.Start {
				p.Start = s
			}
			if first || end > p.End {
				p.End = end
			}
			first = false
			p.Hunks = true
		}
	}
	return p
}

// near reports whether a mark recorded at p may be shown as lapsed on an
// item at q.
func (p Place) near(q Place) bool {
	samePath := (p.OldPath != "" && p.OldPath == q.OldPath) || (p.NewPath != "" && p.NewPath == q.NewPath)
	if !samePath || p.Kind != q.Kind || p.Hunks != q.Hunks {
		return false
	}
	return !p.Hunks || (p.Start <= q.End && q.Start <= p.End)
}

// Scope returns the scope of marks for a change set: the full SHA-256 of
// its base manifest (ruling R22.4). Marks of one scope never apply in
// another.
// A change set built by hand, without a loader, has no manifest: its base
// tree id scopes it.
func Scope(cs *changeset.ChangeSet) (string, error) {
	switch {
	case cs == nil || cs.Base.Manifest == "" && cs.Base.Tree == "":
		return "", errors.New("reviewdoc: the change set has no base manifest to scope marks by")
	case cs.Base.Manifest == "":
		return cs.Base.Tree, nil
	}
	return cs.Base.Manifest, nil
}

// excerptOf copies the facts of change c into an excerpt. Bytes are
// aliased, not copied.
func excerptOf(id ledger.AtomID, c *changeset.Change) Excerpt {
	e := Excerpt{
		Atom: id, Kind: c.Kind, Path: c.Path, From: c.From,
		OldMode: c.OldMode, NewMode: c.NewMode, Content: c.Content,
		Detail: c.Detail, Rule: c.Rule, OldOID: c.OldOID, NewOID: c.NewOID,
	}
	if len(c.Old) > 0 || len(c.New) > 0 {
		e.Parts = append(e.Parts, Part{Old: c.Old, New: c.New})
	}
	for _, h := range c.Hunks {
		e.Parts = append(e.Parts, Part{Lines: true, BaseOff: h.BaseOff, BaseLine: h.Base.Start,
			TargetOff: h.TargetOff, TargetLine: h.Target.Start, Old: h.Old, New: h.New})
	}
	return e
}

// hasher writes length-prefixed fields, so that no two different field
// sequences give the same byte stream.
type hasher struct{ h hash.Hash }

func newHasher(domain string) hasher {
	h := hasher{sha256.New()}
	h.str(domain)
	return h
}

func (h hasher) num(v uint64) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], v)
	h.h.Write(n[:])
}

func (h hasher) bytes(b []byte) {
	h.num(uint64(len(b)))
	h.h.Write(b)
}

func (h hasher) str(s string) {
	h.num(uint64(len(s)))
	h.h.Write([]byte(s))
}

func (h hasher) sum() (out [32]byte) {
	copy(out[:], h.h.Sum(nil))
	return out
}

// hashContent returns the content id and the side digests of an item with
// the given paths and excerpts, in scope.
func hashContent(scope, oldPath, newPath string, ex []Excerpt) (ContentID, Digest, Digest) {
	c := newHasher("kaagaz review item v1")
	o := newHasher("kaagaz review item old bytes v1")
	n := newHasher("kaagaz review item new bytes v1")
	c.str(scope)
	c.str(oldPath)
	c.str(newPath)
	c.num(uint64(len(ex)))
	for _, e := range ex {
		c.num(uint64(e.Kind))
		c.str(e.Path)
		c.str(e.From)
		c.num(uint64(e.OldMode))
		c.num(uint64(e.NewMode))
		c.num(uint64(e.Content))
		c.str(e.Detail)
		c.str(e.Rule)
		c.str(e.OldOID)
		c.str(e.NewOID)
		c.num(uint64(len(e.Parts)))
		o.num(uint64(len(e.Parts)))
		n.num(uint64(len(e.Parts)))
		for _, p := range e.Parts {
			lines := uint64(0)
			if p.Lines {
				lines = 1
			}
			c.num(lines)
			c.num(uint64(p.BaseOff))
			c.num(uint64(p.BaseLine))
			c.bytes(p.Old)
			c.bytes(p.New)
			o.bytes(p.Old)
			n.bytes(p.New)
		}
	}
	return ContentID(c.sum()), Digest(o.sum()), Digest(n.sum())
}

// title names a file change in an item's first line: its path, or
// "old → new" when the two differ. Paths holding anything but plain path
// characters are quoted (see token).
func title(f *changeset.FileChange) string {
	if f.OldPath != "" && f.NewPath != "" && f.OldPath != f.NewPath {
		return token(f.OldPath) + " → " + token(f.NewPath)
	}
	return token(f.Path())
}

// derive builds the items of a ledger, in ledger order, without marks: one
// per unit. It is a pure function of the ledger's change set.
func derive(l *ledger.Ledger, scope string, o Options) ([]*Item, error) {
	items := make([]*Item, 0, len(l.Units))
	for i := range l.Units {
		u := &l.Units[i]
		f := u.File
		if f == nil {
			return nil, fmt.Errorf("reviewdoc: unit %v has no file", u.ID)
		}
		it := &Item{
			Unit: u.ID, Atoms: append([]ledger.AtomID(nil), u.Atoms...),
			OldPath: f.OldPath, NewPath: f.NewPath, seq: i, file: f,
			Header: Header{
				Title: title(f), Status: f.Status, Labels: append([]string(nil), f.Labels...),
				Note: f.Note, Similarity: f.Similarity, Coarse: f.Precision == diffcore.Coarse,
			},
		}
		var unheld []string
		for _, id := range u.Atoms {
			a, ok := l.Atom(id)
			if !ok || a.Change == nil {
				return nil, fmt.Errorf("reviewdoc: unit %v holds unknown atom %v", u.ID, id)
			}
			ex := excerptOf(id, a.Change)
			sideKinds(&ex, f)
			it.Excerpts = append(it.Excerpts, ex)
			unheld = append(unheld, notHeld(a.Change, f)...)
		}
		it.Content, it.Old, it.New = hashContent(scope, it.OldPath, it.NewPath, it.Excerpts)
		it.Unmarkable = unmarkable(it.Excerpts)
		if it.Unmarkable == "" && len(unheld) > 0 {
			it.Unmarkable = strings.Join(unheld, "; ")
		}
		it.Tags = tags(it.OldPath, it.NewPath, it.Excerpts)
		items = append(items, it)
	}
	fs := study(l, items, o)
	for i, it := range items {
		it.Lane, it.Reasons, it.Score = classifyWith(it.Header, it.OldPath, it.NewPath, it.Excerpts, fs[i].extra)
	}
	return items, nil
}

// unmarkable returns why excerpts cannot be marked reviewed, or "". An
// item is outside the count (claim.Internals, claim.NotExamined) only when
// every excerpt is .git internals or a nested repository (a stray .git):
// beside anything else it blocks.
func unmarkable(ex []Excerpt) string {
	internals, nested := 0, 0
	for _, e := range ex {
		switch e.Kind {
		case changeset.KindUnreadable:
			return "the file could not be read, so its content is unknown"
		case changeset.KindUnexamined:
			if e.Detail == changeset.NestedRepoDetail || e.Detail == changeset.StrayGitDetail {
				nested++
				continue
			}
			return "the tree was not examined, so its content is unknown"
		case changeset.KindNested:
			internals++
		}
	}
	switch {
	case internals+nested == 0:
		return ""
	case internals+nested < len(ex):
		return "the tree was not examined, so its content is unknown"
	case nested == 0:
		return claim.Internals
	}
	return claim.NotExamined
}

// notHeld names each side of c that the change set does not hold
// (changeset.Change.Unheld): "content not held: N bytes, SHA-256 H", or,
// when the size is not known (a file of a group under an ignored entry),
// "content not held: over the size bound, SHA-256 H". Such an item is shown
// as that line and can never be marked (ruling R16, narrowed): nothing of
// its bytes was shown.
func notHeld(c *changeset.Change, f *changeset.FileChange) []string {
	o, n := c.Unheld()
	var out []string
	for _, side := range []struct {
		unheld bool
		oid    string
		e      changeset.Entry
	}{{o, c.OldOID, f.Old}, {n, c.NewOID, f.New}} {
		if !side.unheld {
			continue
		}
		size := "over the size bound"
		if !f.Grouped && side.e.Data == nil && side.e.Size > 0 && side.e.Sum.String() == side.oid {
			size = fmt.Sprintf("%d bytes", side.e.Size)
		}
		out = append(out, fmt.Sprintf("content not held: %s, SHA-256 %s", size, token(side.oid)))
	}
	return out
}

// FileChange returns the item's underlying file change from the change set, if any.
func (it *Item) FileChange() *changeset.FileChange { return it.file }

// HasTag reports whether the item carries tag.
func (it *Item) HasTag(tag string) bool {
	for _, t := range it.Tags {
		if t == tag {
			return true
		}
	}
	return false
}
