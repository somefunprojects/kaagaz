package comments

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Draft returns the open comments in creation order: what the next Seal
// would send, and what it would leave and why.
func (b *Book) Draft() []DraftItem {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []DraftItem
	for _, id := range b.order {
		c := b.comments[id]
		if c.State != Open {
			continue
		}
		it := DraftItem{View: b.view(c)}
		switch {
		case c.Excluded:
			it.Blocked = "excluded"
		case it.Status == Orphaned:
			it.Blocked = "orphaned"
		case len(c.Body) > b.opts.MaxBody:
			it.Blocked = "too long"
		default:
			it.Included = true
		}
		out = append(out, it)
	}
	return out
}

// Seal makes a batch of the open comments that are not excluded (and not
// orphaned, unless opts.IncludeOrphaned), in creation order, and moves them
// to Sent, all in one record. It returns ErrEmptyBatch if there are none.
// The batch starts in delivery state Sealed.
func (b *Book) Seal(opts SealOptions) (Batch, error) {
	if len(opts.Note) > b.opts.MaxBody {
		return Batch{}, b.tooLong(len(opts.Note))
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	bt := &Batch{Note: opts.Note, EditDiff: opts.EditDiff, Delivery: Sealed, Seq: len(b.border) + 1}
	for _, id := range b.order {
		c := b.comments[id]
		if c.State != Open || c.Excluded || opts.Except[id] || len(c.Body) > b.opts.MaxBody {
			continue // a body over the limit (another writer's) waits to be shortened: no batch exceeds it
		}
		v, snap := b.viewSnap(c)
		if v.Status == Orphaned && !opts.IncludeOrphaned {
			continue
		}
		it := Item{Comment: id, Path: c.Path, Author: c.Author, Body: c.Body,
			Notes: append([]Note(nil), c.Notes...), Status: v.Status, Reason: v.Reason,
			Anchor: c.Anchor, Now: v.Now, Base: copyBase(c.Base), NowBase: v.NowBase}
		if v.Status == Changed {
			now := snap.Text().Slice(v.Start, v.End).String()
			it.NowText, it.NowTail = cutQuote(now, b.opts.MaxQuote)
			it.NowLen = len(now)
		}
		bt.Items = append(bt.Items, it)
	}
	if len(bt.Items) == 0 {
		return Batch{}, ErrEmptyBatch
	}
	raw, err := b.newID("b_", func(s string) bool { return b.batches[BatchID(s)] != nil })
	if err != nil {
		return Batch{}, err
	}
	bt.ID = BatchID(raw)
	bt.SealedAt = b.opts.Now().UTC()
	if err := b.commit(&record{Ev: evSealed, Batch: bt}); err != nil {
		return Batch{}, err
	}
	return copyBatch(b.batches[bt.ID]), nil
}

// copyBatch returns bt with nothing shared: a caller may do what it likes
// with the result.
func copyBatch(bt *Batch) Batch {
	out := *bt
	out.Items = make([]Item, len(bt.Items))
	for i, it := range bt.Items {
		it.Notes = append([]Note(nil), it.Notes...)
		it.Base = copyBase(it.Base)
		if it.Since != nil {
			since := *it.Since
			it.Since = &since
		}
		out.Items[i] = it
	}
	return out
}

// BatchNow returns the batch with each item as it stands now instead of as
// it stood at sealing: Status, Reason, Now, the text now and Path are read
// again from the Book and its attached buffers. Where any of them differs
// from what was sealed, Item.Since says what was sealed. Bodies, notes and
// quotes are the sealed ones. Nothing is stored. This is what is rendered
// when a batch is finally sent, so a batch that waited does not go out with
// positions from before the wait.
func (b *Book) BatchNow(id BatchID) (Batch, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	bt := b.batches[id]
	if bt == nil {
		return Batch{}, ErrNotFound
	}
	out := copyBatch(bt)
	for i := range out.Items {
		it := &out.Items[i]
		sealed := AsSealed{Status: it.Status, Now: it.Now, Path: it.Path, NowBase: it.NowBase}
		text := [3]any{it.NowText, it.NowTail, it.NowLen}
		c := b.comments[it.Comment]
		if c == nil {
			sealed.Gone = true
			it.Since = &sealed
			it.Status, it.Reason, it.Now, it.NowBase = Unchecked, ReasonNone, Lines{}, ""
			it.NowText, it.NowTail, it.NowLen = "", "", 0
			continue
		}
		v, snap := b.viewSnap(c)
		it.Path, it.Status, it.Reason, it.Now, it.NowBase = c.Path, v.Status, v.Reason, v.Now, v.NowBase
		it.NowText, it.NowTail, it.NowLen = "", "", 0
		if v.Status == Changed {
			now := snap.Text().Slice(v.Start, v.End).String()
			it.NowText, it.NowTail = cutQuote(now, b.opts.MaxQuote)
			it.NowLen = len(now)
		}
		if sealed.Status != it.Status || sealed.Now != it.Now || sealed.Path != it.Path || sealed.NowBase != it.NowBase ||
			text != [3]any{it.NowText, it.NowTail, it.NowLen} {
			it.Since = &sealed
		}
	}
	return out, nil
}

// Batch returns the batch with id.
func (b *Book) Batch(id BatchID) (Batch, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	bt := b.batches[id]
	if bt == nil {
		return Batch{}, false
	}
	return copyBatch(bt), true
}

// Batches returns every batch in sealing order.
func (b *Book) Batches() []Batch {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Batch, 0, len(b.border))
	for _, id := range b.border {
		out = append(out, copyBatch(b.batches[id]))
	}
	return out
}

// transitions lists, for each delivery state that is not final, the states
// SetDelivery may move it to.
var transitions = map[DeliveryState][]DeliveryState{
	Sealed: {Sealed, Held, Withdrawn, Failed},
	Held:   {Held, Sending, Withdrawn, Failed},
	// Not Sending again: Held -> Sending is the claim that makes a send
	// at-most-once, and only one caller may win it (see SetDelivery).
	Sending:   {Held, Queued, Delivered, Uncertain, Rejected, HandedOver},
	Queued:    {Queued, Delivered, Done, Failed, Uncertain},
	Delivered: {Delivered, Done, Failed, Uncertain},
	Uncertain: {Uncertain, Done, Failed},
}

// SetDelivery moves a batch's delivery state along the table above (a state
// other than Sending may also be set again, to change its detail).
//
// The move to Sending is a compare-and-set: the check and the record happen
// under the Book's lock, and Sending -> Sending is not in the table, so of
// any number of callers that saw a batch Held and try to claim it, exactly
// one gets nil; the others get ErrTransition and must not send. Across
// processes the same holds because a sidecar has one Book: FileJournal's
// exclusive lock makes a second process's OpenFileJournal fail (ErrLocked). A final state returns
// ErrBatchClosed, any other move not in the table ErrTransition; neither
// changes anything. The first non-empty Target binds the batch to a session
// for good; a different one later returns ErrBound. Failed, Rejected and
// Withdrawn return the batch's
// comments that are still Sent without an outcome to Open.
//
// DeliveryUpdate.Taken records that a human said a HandedOver batch was
// taken (Batch.Taken): the only change a final state accepts.
func (b *Book) SetDelivery(id BatchID, u DeliveryUpdate) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	bt := b.batches[id]
	if bt == nil {
		return ErrNotFound
	}
	if u.Taken {
		// The one change of a final state: a human said a hand-over was
		// taken. Recorded once; saying it again changes nothing.
		switch {
		case bt.Delivery != HandedOver || u.State != HandedOver:
			return fmt.Errorf("%w: %s is %s; only a handed-over batch can be taken", ErrTransition, id, bt.Delivery)
		case u.Target != "" && u.Target != bt.Target:
			return fmt.Errorf("%w: %s is for %q", ErrBound, id, bt.Target)
		case bt.Taken:
			return nil
		}
		return b.commit(&record{Ev: evTaken, BatchID: id})
	}
	if bt.Delivery.Final() {
		return fmt.Errorf("%w: %s is %s", ErrBatchClosed, id, bt.Delivery)
	}
	ok := false
	for _, to := range transitions[bt.Delivery] {
		ok = ok || to == u.State
	}
	if !ok {
		return fmt.Errorf("%w: %s from %s to %q", ErrTransition, id, bt.Delivery, u.State)
	}
	if u.Target != "" && bt.Target != "" && u.Target != bt.Target {
		return fmt.Errorf("%w: %s is for %q", ErrBound, id, bt.Target)
	}
	if !utf8.ValidString(u.Target) {
		return ErrUTF8
	}
	if u.State == Sending {
		target := bt.Target
		if target == "" {
			target = u.Target
		}
		if err := b.gate(bt.ID, target); err != nil {
			return err
		}
	}
	u.Detail = machineText(u.Detail)
	if bt.Delivery == u.State && bt.Detail == u.Detail && (u.Target == "" || u.Target == bt.Target) {
		return nil
	}
	return b.commit(&record{Ev: evDelivery, BatchID: id, State: u.State, Target: u.Target, Detail: u.Detail})
}

// gate returns a *GateError if another batch bound to target holds that
// session: one handed over and not said taken (the clipboard or terminal may
// still hold it unread), one being sent, or one whose delivery is uncertain
// (a human must decide first). b.mu is held. These are the gates that block
// sending which the sidecar can know; an Outbox's own (order behind a held
// batch, an agent that cannot queue) come on top.
func (b *Book) gate(self BatchID, target string) error {
	if target == "" {
		return nil
	}
	for _, id := range b.border {
		o := b.batches[id]
		if id == self || o.Target != target {
			continue
		}
		switch {
		case o.Delivery == HandedOver && !o.Taken:
			return &GateError{Blocker: id, State: o.Delivery, Untaken: true}
		case o.Delivery == Sending, o.Delivery == Uncertain:
			return &GateError{Blocker: id, State: o.Delivery}
		}
	}
	return nil
}

// SendGate returns the error SetDelivery would return now, for the gates of
// the session, if batch id were moved to Sending (a *GateError), or nil. It is
// a reading of this moment: SetDelivery checks again in the same step as the
// claim.
func (b *Book) SendGate(id BatchID) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	bt := b.batches[id]
	if bt == nil {
		return ErrNotFound
	}
	return b.gate(id, bt.Target)
}

// RetryDelivery is the human choosing to send an Uncertain batch again,
// knowing the agent may get it twice. It moves the batch to Held and is the
// only way out of Uncertain other than Done and Failed.
func (b *Book) RetryDelivery(id BatchID) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	bt := b.batches[id]
	if bt == nil {
		return ErrNotFound
	}
	if bt.Delivery != Uncertain {
		return fmt.Errorf("%w: %s is %s, not uncertain", ErrTransition, id, bt.Delivery)
	}
	return b.commit(&record{Ev: evRetry, BatchID: id})
}

// SettleDelivery ends a batch's uncertainty on the agent side's own word,
// given in evidence: it does not have the batch (Held: sending it is then
// not a duplicate), it holds it (Queued) or it is working on it (Delivered).
// It applies only to an Uncertain batch and is logged as its own event.
// (That the turn has ended is recorded with SetDelivery: Done or Failed.)
func (b *Book) SettleDelivery(id BatchID, to DeliveryState, evidence string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	bt := b.batches[id]
	if bt == nil {
		return ErrNotFound
	}
	if bt.Delivery != Uncertain || !oneOf(to, Held, Queued, Delivered) {
		return fmt.Errorf("%w: %s from %s to %q", ErrTransition, id, bt.Delivery, to)
	}
	return b.commit(&record{Ev: evSettled, BatchID: id, State: to, Detail: machineText(evidence)})
}

const maxNote = 2000

// oneLine folds s to a single line of at most maxNote bytes.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxNote {
		s = cutHead(s, maxNote) + fmt.Sprintf("… (cut at %d bytes)", maxNote)
	}
	return s
}

// ReportOutcome records what the agent did about a comment of a batch, with
// an optional one-line note (folded to one line, cut at 2000 bytes). The
// first outcome for a (batch, comment) wins. It refuses, changing nothing:
// a comment not in the batch (ErrNotInBatch), a comment since deleted
// (ErrNotFound), one no longer Sent in this batch or a batch that was never
// accepted by an agent (ErrStale), a second outcome (ErrOutcomeSet).
func (b *Book) ReportOutcome(batch BatchID, id ID, o Outcome, note string) error {
	if o != Edited && o != Replied && o != Declined {
		return ErrBadOutcome
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	bt := b.batches[batch]
	if bt == nil {
		return ErrNotFound
	}
	in := false
	for _, it := range bt.Items {
		in = in || it.Comment == id
	}
	if !in {
		return ErrNotInBatch
	}
	c := b.comments[id]
	if c == nil {
		return ErrNotFound
	}
	switch bt.Delivery {
	case Queued, Delivered, Uncertain, Done:
	default:
		return fmt.Errorf("%w: batch is %s", ErrStale, bt.Delivery)
	}
	if c.Batch != batch || c.State != Sent {
		return ErrStale
	}
	if c.Outcome != OutcomeNone {
		return ErrOutcomeSet
	}
	rec := &record{Ev: evOutcome, BatchID: batch, ID: id, Outcome: o}
	if note = oneLine(machineText(note)); note != "" {
		rec.Note = &Note{Author: Agent, Text: note, At: b.opts.Now().UTC(), Batch: batch}
	}
	return b.commit(rec)
}

// TakeDrafts copies every draft of from (an open comment, never in a batch)
// into b as it stands: the same id, body, author, anchor, saved place,
// notes and flags. A draft b already holds (the same id) is passed over, so
// taking again after a failure (the journal could not write) never doubles
// one. It returns the ids b now holds that it did not before. Call it with
// the drafts' files detached from b: Attach places them, as it places every
// comment of its file. Check them in from first (Checkpoint) so that their
// saved places are the ones the person sees.
func (b *Book) TakeDrafts(from *Book) ([]ID, error) {
	if from == b {
		return nil, nil
	}
	from.mu.Lock()
	var drafts []Comment
	for _, id := range from.order {
		if c := from.comments[id]; c.State == Open {
			drafts = append(drafts, copyComment(c))
		}
	}
	from.mu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	var took []ID
	for i := range drafts {
		c := &drafts[i]
		if b.comments[c.ID] != nil {
			continue
		}
		if err := b.commit(&record{Ev: evComment, Comment: c}); err != nil {
			return took, err
		}
		took = append(took, c.ID)
	}
	return took, nil
}

// copyComment returns c with nothing shared.
func copyComment(c *Comment) Comment {
	out := *c
	out.Notes = append([]Note(nil), c.Notes...)
	out.Base = copyBase(c.Base)
	if c.Saved != nil {
		s := *c.Saved
		out.Saved = &s
	}
	return out
}
