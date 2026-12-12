package comments

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/posixpath"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Options configures a Book.
type Options struct {
	// Now stamps records. Default time.Now.
	Now func() time.Time
	// NewID returns a fresh identifier with the given prefix ("c_" or
	// "b_"). The Book asks again if it is taken. Default: the prefix and
	// eight random hex digits.
	NewID func(prefix string) string
	// MaxQuote is the longest quote stored whole, in bytes. Default 64 KiB.
	MaxQuote int
	// MaxBody is the longest body or note accepted, in bytes. Default
	// MaxText.
	MaxBody int
}

// MaxText is the one limit on a comment's text: the longest body or note a
// Book takes by default (Options.MaxBody), the most the comment box lets
// the person type or paste, and what a box shows whole. 64 KiB: what the
// Book has taken since its first version, so no draft kept by an older
// build is over it.
const MaxText = 64 << 10

// LoadReport says what Open found in the journal.
type LoadReport struct {
	Records   int // records applied
	TornBytes int // unterminated tail cut off (FileJournal)
	Skipped   []SkippedRecord
	// Interrupted lists batches that were in Sending and are now Uncertain.
	Interrupted []BatchID
}

// SkippedRecord is a record Open could not apply. It is left in the journal.
type SkippedRecord struct {
	Index int // 0-based position in the journal
	Err   string
}

// Book is the comments of one workspace. Its methods are safe for concurrent
// use.
type Book struct {
	mu   sync.Mutex
	j    Journal
	opts Options

	comments map[ID]*Comment
	order    []ID // creation order
	batches  map[BatchID]*Batch
	border   []BatchID
	// lastOrder is the highest Batch.Order handed out.
	lastOrder int
	docs      map[string]*doc
	// bases are the base files attached by AttachBase, by base path.
	bases  map[string]*baseDoc
	report LoadReport
	closed bool
}

// doc is an attached file.
type doc struct {
	buf      *buffer.Buffer
	marks    map[ID]marker.ID
	lost     map[ID]placement // comments Attach could not place
	hashRev  buffer.Rev
	hash     string
	hashedOK bool
}

func (d *doc) fileHash(s *buffer.Snapshot) string {
	if d.hashedOK && d.hashRev == s.Rev() {
		return d.hash
	}
	h := hashRope(s.Text(), 0, s.Text().Len())
	d.hash, d.hashRev, d.hashedOK = h, s.Rev(), true
	return h
}

const recordVersion = 1

type savedMark struct {
	ID ID `json:"id"`
	SavedPos
}

// record is one line of the journal.
type record struct {
	V       int           `json:"v"`
	Ev      string        `json:"ev"`
	T       time.Time     `json:"t"`
	ID      ID            `json:"id,omitempty"`
	Path    string        `json:"path,omitempty"`
	To      string        `json:"to,omitempty"`
	Body    string        `json:"body,omitempty"`
	Author  Author        `json:"author,omitempty"`
	Via     string        `json:"via,omitempty"`
	Anchor  *Anchor       `json:"anchor,omitempty"`
	Pos     *SavedPos     `json:"pos,omitempty"`
	Hash    string        `json:"hash,omitempty"`
	Marks   []savedMark   `json:"marks,omitempty"`
	Note    *Note         `json:"note,omitempty"`
	Flag    bool          `json:"flag,omitempty"`
	Batch   *Batch        `json:"batch,omitempty"`
	BatchID BatchID       `json:"batch_id,omitempty"`
	Outcome Outcome       `json:"outcome,omitempty"`
	State   DeliveryState `json:"state,omitempty"`
	Target  string        `json:"target,omitempty"`
	Detail  string        `json:"detail,omitempty"`
	Comment *Comment      `json:"comment,omitempty"`
	// BaseSide is set on a created record for a comment on removed lines.
	BaseSide *BaseSide `json:"base_side,omitempty"`
}

// Event names of the journal.
const (
	evCreated    = "created"
	evEdited     = "edited"
	evNote       = "note"
	evDeleted    = "deleted"
	evResolved   = "resolved"
	evReopened   = "reopened"
	evExcluded   = "excluded"
	evReanchored = "reanchored"
	evMoved      = "moved"
	evAnchored   = "anchored"
	evSealed     = "sealed"
	evDelivery   = "delivery"
	evRetry      = "retry"
	evSettled    = "settled" // an uncertain batch settled by the agent side's own word
	evTaken      = "taken"   // a human said a handed-over batch was taken
	evOutcome    = "outcome"
	evComment    = "comment" // a whole comment, written by Compact
	evBatch      = "batch"   // a whole batch, written by Compact
)

// OpenBook replays j and returns its Book. Records that cannot be applied are
// skipped and listed in Report.
func OpenBook(j Journal, opts Options) (*Book, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.NewID == nil {
		opts.NewID = randomID
	}
	if opts.MaxQuote <= 0 {
		opts.MaxQuote = defaultMaxQuote
	}
	if opts.MaxBody <= 0 {
		opts.MaxBody = MaxText
	}
	b := &Book{
		j: j, opts: opts,
		comments: map[ID]*Comment{},
		batches:  map[BatchID]*Batch{},
		docs:     map[string]*doc{},
		bases:    map[string]*baseDoc{},
	}
	recs, jrep, err := j.Load()
	if err != nil {
		return nil, err
	}
	b.report.TornBytes = jrep.TornBytes
	for i, line := range recs {
		var rec record
		err := json.Unmarshal(line, &rec)
		if err == nil && rec.V != recordVersion {
			err = fmt.Errorf("unknown record version %d", rec.V)
		}
		if err == nil {
			err = b.apply(&rec, false)
		}
		if err != nil {
			b.report.Skipped = append(b.report.Skipped, SkippedRecord{Index: i, Err: err.Error()})
			continue
		}
		b.report.Records++
	}
	for _, id := range b.border {
		if b.batches[id].Delivery == Sending {
			rec := &record{Ev: evDelivery, BatchID: id, State: Uncertain,
				Detail: "the editor stopped while sending; the agent may or may not have it"}
			if err := b.commit(rec); err != nil {
				return nil, err
			}
			b.report.Interrupted = append(b.report.Interrupted, id)
		}
	}
	return b, nil
}

func randomID(prefix string) string {
	var raw [4]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(raw[:])
}

// Durable reports whether what the Book holds outlives the process: its
// journal is not a MemJournal.
func (b *Book) Durable() bool {
	_, mem := b.j.(*MemJournal)
	return !mem
}

// Report returns what Open found.
func (b *Book) Report() LoadReport {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.report
	r.Skipped = append([]SkippedRecord(nil), r.Skipped...)
	r.Interrupted = append([]BatchID(nil), r.Interrupted...)
	return r
}

func copySaved(s *SavedPos) *SavedPos {
	if s == nil {
		return nil
	}
	out := *s
	if s.Cur != nil {
		cur := *s.Cur
		out.Cur = &cur
	}
	return &out
}

// Close closes the journal. Attached buffers keep their markers.
func (b *Book) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	return b.j.Close()
}

// commit appends rec to the journal and applies it. On any error the Book
// is unchanged.
//
// What is applied is not rec but the record decoded again from the line
// that was appended, so the Book holds exactly what a replay would build,
// and holds nothing that the caller can still reach. A record with a string
// that is not valid UTF-8 is refused (ErrUTF8): JSON cannot carry it, and a
// journal that silently stored something else would differ from memory.
func (b *Book) commit(rec *record) error {
	if b.closed {
		return ErrClosed
	}
	rec.V = recordVersion
	rec.T = b.opts.Now().UTC()
	if !stringsValid(reflect.ValueOf(rec)) {
		return ErrUTF8
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	var stored record
	if err := json.Unmarshal(line, &stored); err != nil {
		return err
	}
	if err := b.apply(&stored, true); err != nil {
		return err
	}
	if err := b.j.Append(line); err != nil {
		return &notWritten{err}
	}
	if err := b.apply(&stored, false); err != nil {
		panic("comments: record applied differently after it was checked: " + err.Error())
	}
	return nil
}

var timeType = reflect.TypeOf(time.Time{})

// stringsValid reports whether every string reachable from v is valid UTF-8.
func stringsValid(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		return utf8.ValidString(v.String())
	case reflect.Pointer, reflect.Interface:
		return v.IsNil() || stringsValid(v.Elem())
	case reflect.Struct:
		if v.Type() == timeType {
			return true
		}
		for i := range v.NumField() {
			if !stringsValid(v.Field(i)) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if !stringsValid(v.Index(i)) {
				return false
			}
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			if !stringsValid(it.Key()) || !stringsValid(it.Value()) {
				return false
			}
		}
	}
	return true
}

// machineText makes text that an agent or a port reported storable and
// showable: bytes that are not valid UTF-8 become U+FFFD, and control,
// invisible and direction-changing characters become visible escapes
// (display.Safe), before the text is stored or shown, so memory, journal and
// display agree and nothing an agent wrote can repaint a terminal or reorder
// a line on screen.
func machineText(s string) string { return display.Safe(strings.ToValidUTF8(s, "\uFFFD")) }

const idForm = "[A-Za-z0-9][A-Za-z0-9_-]{0,39}"

var idRE = regexp.MustCompile("^" + idForm + "$")

// validID reports whether s can be a comment or batch id: short, and made
// only of characters that mean nothing in a prompt, a path or a log line.
func validID(s string) bool { return idRE.MatchString(s) }

// ValidID reports whether s has the form of a comment or batch id: a letter
// or digit followed by at most 39 letters, digits, "_" or "-". The Book
// never holds an id of another form, whether it generated the id or read it
// from a journal.
func ValidID(s string) bool { return validID(s) }

func oneOf[T comparable](v T, set ...T) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

func validNotes(notes []Note) bool {
	for _, n := range notes {
		if !oneOf(n.Author, Human, Agent) || (n.Batch != "" && !validID(string(n.Batch))) {
			return false
		}
	}
	return true
}

// validComment and validBatch check what a record claims before it becomes
// part of the Book: ids of the documented form, enums with known values.
// They run for live records and replayed ones alike, so a journal written
// elsewhere cannot bring in an id or a status that is not what it says.
func validComment(c *Comment) bool {
	return validID(string(c.ID)) && oneOf(c.Author, Human, Agent) && len(c.Via) <= MaxVia && validBase(c.Base, c.Saved) &&
		oneOf(c.State, Open, Sent, Resolved) &&
		oneOf(c.Outcome, OutcomeNone, Edited, Replied, Declined) &&
		(c.Batch == "" || validID(string(c.Batch))) && validNotes(c.Notes)
}

func validDelivery(s DeliveryState) bool {
	return oneOf(s, Sealed, Held, Sending, Queued, Delivered, Uncertain, Done, Failed, Rejected, Withdrawn, HandedOver)
}

func validBatch(bt *Batch) bool {
	if !validID(string(bt.ID)) || !validDelivery(bt.Delivery) || len(bt.Items) == 0 || (bt.Taken && bt.Delivery != HandedOver) {
		return false
	}
	for _, it := range bt.Items {
		if !validID(string(it.Comment)) || !oneOf(it.Author, Human, Agent) ||
			!oneOf(it.Status, Current, Moved, Changed, Orphaned, Unchecked) ||
			!oneOf(it.Reason, ReasonNone, ReasonTextDeleted, ReasonQuoteNotFound, ReasonQuoteAmbiguous) ||
			!validNotes(it.Notes) || it.Base != nil && (it.Base.Base == "" || it.Base.Label == "") ||
			it.Base == nil && it.NowBase != "" {
			return false
		}
	}
	return true
}

// apply changes the Book by one record. With dry set it only checks that the
// record can be applied. It is the single definition of what a record means,
// for live changes and for replay alike.
func (b *Book) apply(rec *record, dry bool) error {
	need := func(id ID) (*Comment, error) {
		c := b.comments[id]
		if c == nil {
			return nil, fmt.Errorf("%s: comment %q: %w", rec.Ev, id, ErrNotFound)
		}
		return c, nil
	}
	needBatch := func(id BatchID) (*Batch, error) {
		bt := b.batches[id]
		if bt == nil {
			return nil, fmt.Errorf("%s: batch %q: %w", rec.Ev, id, ErrNotFound)
		}
		return bt, nil
	}
	switch rec.Ev {
	case evCreated:
		if rec.ID == "" || rec.Path == "" || rec.Anchor == nil {
			return fmt.Errorf("created: incomplete record")
		}
		if !validID(string(rec.ID)) || !oneOf(rec.Author, Human, Agent) || len(rec.Via) > MaxVia {
			return fmt.Errorf("created: %w", ErrInvalid)
		}
		if b.comments[rec.ID] != nil {
			return fmt.Errorf("created: comment %q exists", rec.ID)
		}
		if !validBase(rec.BaseSide, rec.Pos) {
			return fmt.Errorf("created: %w", ErrInvalid)
		}
		if dry {
			return nil
		}
		c := &Comment{ID: rec.ID, Path: rec.Path, Body: rec.Body, Author: rec.Author, Via: rec.Via,
			State: Open, Anchor: *rec.Anchor, Saved: rec.Pos, Created: rec.T, Base: copyBase(rec.BaseSide)}
		b.comments[c.ID] = c
		b.order = append(b.order, c.ID)
	case evComment:
		if rec.Comment == nil || rec.Comment.ID == "" || rec.Comment.Path == "" {
			return fmt.Errorf("comment: incomplete record")
		}
		if !validComment(rec.Comment) {
			return fmt.Errorf("comment: %w", ErrInvalid)
		}
		if b.comments[rec.Comment.ID] != nil {
			return fmt.Errorf("comment: comment %q exists", rec.Comment.ID)
		}
		if dry {
			return nil
		}
		c := *rec.Comment
		b.comments[c.ID] = &c
		b.order = append(b.order, c.ID)
	case evEdited:
		c, err := need(rec.ID)
		if err != nil || dry {
			return err
		}
		c.Body = rec.Body
	case evNote:
		c, err := need(rec.ID)
		if err != nil {
			return err
		}
		if rec.Note == nil {
			return fmt.Errorf("note: incomplete record")
		}
		if !validNotes([]Note{*rec.Note}) {
			return fmt.Errorf("note: %w", ErrInvalid)
		}
		if dry {
			return nil
		}
		c.Notes = append(c.Notes, *rec.Note)
		if rec.Note.Author == Human && c.State != Open {
			c.State, c.Outcome = Open, OutcomeNone
		}
	case evDeleted:
		if _, err := need(rec.ID); err != nil || dry {
			return err
		}
		delete(b.comments, rec.ID)
		for i, id := range b.order {
			if id == rec.ID {
				b.order = append(b.order[:i:i], b.order[i+1:]...)
				break
			}
		}
	case evResolved:
		c, err := need(rec.ID)
		if err != nil || dry {
			return err
		}
		c.State = Resolved
	case evReopened:
		c, err := need(rec.ID)
		if err != nil || dry {
			return err
		}
		c.State, c.Outcome = Open, OutcomeNone
	case evExcluded:
		c, err := need(rec.ID)
		if err != nil || dry {
			return err
		}
		c.Excluded = rec.Flag
	case evReanchored:
		c, err := need(rec.ID)
		if err != nil {
			return err
		}
		if rec.Anchor == nil {
			return fmt.Errorf("reanchored: incomplete record")
		}
		if dry || c.Base != nil {
			// A comment on removed lines is anchored in its own base, which
			// never changes: no record about a file's text moves it (the
			// live API writes none; one from elsewhere is a no-op, so that
			// compaction keeps the comment as it was made).
			return nil
		}
		c.Anchor, c.Saved = *rec.Anchor, rec.Pos
	case evMoved:
		if rec.Path == "" || rec.To == "" {
			return fmt.Errorf("moved: incomplete record")
		}
		if dry {
			return nil
		}
		for _, c := range b.comments {
			// A comment on removed lines is in the base, which a rename in
			// the working tree does not change.
			if c.Path == rec.Path && c.Base == nil {
				c.Path = rec.To
			}
		}
	case evAnchored:
		if dry {
			return nil
		}
		for _, m := range rec.Marks {
			// Deleted since: nothing to record. On removed lines: the record
			// is of a file's text, never of the base the comment is in.
			if c := b.comments[m.ID]; c != nil && c.Base == nil {
				pos := m.SavedPos
				pos.FileHash = rec.Hash
				c.Saved = &pos
			}
		}
	case evSealed, evBatch:
		if rec.Batch == nil || rec.Batch.ID == "" {
			return fmt.Errorf("%s: incomplete record", rec.Ev)
		}
		if !validBatch(rec.Batch) {
			return fmt.Errorf("%s: %w", rec.Ev, ErrInvalid)
		}
		if b.batches[rec.Batch.ID] != nil {
			return fmt.Errorf("%s: batch %q exists", rec.Ev, rec.Batch.ID)
		}
		if dry {
			return nil
		}
		bt := *rec.Batch
		b.batches[bt.ID] = &bt
		b.border = append(b.border, bt.ID)
		b.lastOrder = max(b.lastOrder, bt.Order)
		if rec.Ev == evSealed {
			for _, it := range bt.Items {
				if c := b.comments[it.Comment]; c != nil {
					c.State, c.Outcome, c.Batch = Sent, OutcomeNone, bt.ID
				}
			}
		}
	case evDelivery, evSettled:
		bt, err := needBatch(rec.BatchID)
		if err != nil {
			return err
		}
		if !validDelivery(rec.State) {
			return fmt.Errorf("%s: %w", rec.Ev, ErrInvalid)
		}
		if dry {
			return nil
		}
		bt.Delivery, bt.Detail = rec.State, rec.Detail
		if rec.Target != "" && bt.Target == "" {
			bt.Target = rec.Target // bound once; SetDelivery refuses another
		}
		if rec.State == Held && bt.Order == 0 {
			b.lastOrder++
			bt.Order = b.lastOrder
		}
		if rec.State == Failed || rec.State == Rejected || rec.State == Withdrawn {
			for _, it := range bt.Items {
				if c := b.comments[it.Comment]; c != nil && c.Batch == bt.ID && c.State == Sent && c.Outcome == OutcomeNone {
					c.State = Open
				}
			}
		}
	case evTaken:
		bt, err := needBatch(rec.BatchID)
		if err != nil {
			return err
		}
		if bt.Delivery != HandedOver {
			return fmt.Errorf("taken: batch %q is %s: %w", rec.BatchID, bt.Delivery, ErrInvalid)
		}
		if !dry {
			bt.Taken = true
		}
	case evRetry:
		bt, err := needBatch(rec.BatchID)
		if err != nil || dry {
			return err
		}
		bt.Delivery, bt.Detail = Held, "retry chosen by a human"
	case evOutcome:
		if _, err := needBatch(rec.BatchID); err != nil {
			return err
		}
		c, err := need(rec.ID)
		if err != nil {
			return err
		}
		if !oneOf(rec.Outcome, Edited, Replied, Declined) || (rec.Note != nil && !validNotes([]Note{*rec.Note})) {
			return fmt.Errorf("outcome: %w", ErrInvalid)
		}
		if dry {
			return nil
		}
		c.Outcome = rec.Outcome
		if rec.Note != nil {
			c.Notes = append(c.Notes, *rec.Note)
		}
	default:
		return fmt.Errorf("unknown event %q", rec.Ev)
	}
	return nil
}

func cleanPath(p string) (string, error) {
	if p == "" || strings.ContainsRune(p, 0) {
		return "", ErrPath
	}
	p = posixpath.Normalize(p, strings.HasPrefix(p, "/"))
	if p == "" || p == "." || p == "/" {
		return "", ErrPath
	}
	return p, nil
}

func (b *Book) newID(prefix string, taken func(string) bool) (string, error) {
	for range 1000 {
		id := b.opts.NewID(prefix)
		if validID(id) && !taken(id) {
			return id, nil
		}
	}
	return "", fmt.Errorf("comments: Options.NewID keeps returning ids that are taken or not of the form %s", idForm)
}

func (b *Book) checkText(s string) error {
	if strings.TrimSpace(s) == "" {
		return ErrEmptyBody
	}
	if len(s) > b.opts.MaxBody {
		return b.tooLong(len(s))
	}
	if !utf8.ValidString(s) {
		return ErrUTF8
	}
	return nil
}

// tooLong is ErrTooLong for a text of n bytes, saying the limit.
func (b *Book) tooLong(n int) error {
	return fmt.Errorf("%w: %d bytes, %d over the limit of %d", ErrTooLong, n, n-b.opts.MaxBody, b.opts.MaxBody)
}

// SizeName names a byte count as the limit is said: "64 KB", "1000 bytes".
func SizeName(n int) string {
	if n >= 1<<10 && n%(1<<10) == 0 {
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// MaxBody is the longest body this Book takes (Options.MaxBody).
func (b *Book) MaxBody() int { return b.opts.MaxBody }

// TooLong counts the drafts longer than MaxBody: kept by another writer
// (an older journal, a Book with a larger limit). They are kept whole and
// shown; Seal leaves them ("too long") until they are shortened.
func (b *Book) TooLong() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, c := range b.comments {
		if c.State == Open && len(c.Body) > b.opts.MaxBody {
			n++
		}
	}
	return n
}

const attachTries = 8

func commentSpec(start, end int) marker.Spec {
	return marker.Spec{Start: start, End: end, Layer: marker.LayerComment,
		Stick: marker.NeverGrows, OnDelete: marker.Collapse}
}

// lineSpec is commentSpec, but a comment on an empty line (Anchor.Line)
// holds its line break: lines put in right above it move it.
func lineSpec(text rope.Rope, start, end int, line bool) marker.Spec {
	if line && start == end && start < text.Len() {
		end = text.LineStart(text.OffsetToPoint(start).Line + 1)
	}
	return commentSpec(start, end)
}

// pinned is a selection as it was seen, and where it is now.
type pinned struct {
	anchor Anchor   // of the text at the selection's revision
	pos    SavedPos // in the text at the selection's revision
	// gone: the selected text was deleted between that revision and now.
	// There is then no marker.
	gone bool
	mark marker.Mark
}

// pin describes sel in the text of its own revision (what the human saw)
// and places a marker where a marker added at that revision would be now: it
// is moved through every log entry since by marker.Mark.Map, the same rule
// that moves live comments. Nothing is read from the head's text, so an
// edit made after the human looked can only show up as an honest status
// (changed, or orphaned if the text is gone), never as a different quote.
func (b *Book) pin(d *doc, sel Selection) (pinned, error) {
	for range attachTries {
		head := d.buf.Snapshot()
		if sel.Start > sel.End || sel.Start < 0 || buffer.Rev(sel.Rev) > head.Rev() {
			return pinned{}, ErrRange
		}
		seen := head
		if buffer.Rev(sel.Rev) != head.Rev() {
			var err error
			if seen, err = head.At(buffer.Rev(sel.Rev)); err != nil {
				return pinned{}, fmt.Errorf("%w: %v", ErrRange, err)
			}
		}
		text := seen.Text()
		if sel.End > text.Len() || text.ClipOffset(sel.Start, rope.Left) != sel.Start || text.ClipOffset(sel.End, rope.Left) != sel.End {
			return pinned{}, ErrRange
		}
		if sel.Quote != "" && text.Slice(sel.Start, sel.End).String() != sel.Quote {
			return pinned{}, ErrQuote
		}
		p := pinned{anchor: makeAnchor(text, sel.Start, sel.End, b.opts.MaxQuote)}
		p.anchor.Line = sel.Line && sel.Start == sel.End && sel.End < text.Len()
		if seen == head {
			p.pos = SavedPos{FileHash: d.fileHash(head), Start: sel.Start, End: sel.End}
		} else {
			p.pos = SavedPos{FileHash: hashRope(text, 0, text.Len()), Start: sel.Start, End: sel.End}
		}
		m := marker.Mark{Spec: lineSpec(text, sel.Start, sel.End, p.anchor.Line)}
		for entry := range head.Entries(buffer.Rev(sel.Rev)) {
			m = m.Through(entry.Step()) // what an undo or move put back brings it back, as for live comments
		}
		if m.Deleted {
			p.gone, p.pos.Orphaned = true, true
			return p, nil
		}
		mk, err := d.buf.AddMarker(commentSpec(m.Start, m.End))
		if err != nil {
			return pinned{}, fmt.Errorf("%w: %v", ErrRange, err)
		}
		if d.buf.Snapshot().Rev() == head.Rev() {
			p.mark = mk
			return p, nil
		}
		d.buf.RemoveMarker(mk.ID)
	}
	return pinned{}, ErrBusy
}

// Add makes an open comment on sel in the attached file at path.
//
// sel is what the human saw: a range of the buffer at revision sel.Rev. The
// quote, its context and its lines are taken from the text of that revision,
// never from a later one. The comment is then where a comment made at that
// revision would be now: if the text was edited since it is born Changed, and
// if all of it was deleted since it is born Orphaned (ReasonTextDeleted),
// with its quote. If sel.Quote is set and is not the text of the range at
// sel.Rev, Add refuses with ErrQuote. An empty range is a point comment.
func (b *Book) Add(file string, sel Selection, body string, author Author) (View, error) {
	return b.add(file, sel, body, author, "")
}

// MaxVia is the longest Comment.Via, in bytes.
const MaxVia = 64

// AddVia is Add of the person's draft that came from outside the editor
// through program via (1 to MaxVia bytes; Comment.Via).
func (b *Book) AddVia(file string, sel Selection, body, via string) (View, error) {
	if via == "" || len(via) > MaxVia {
		return View{}, fmt.Errorf("comments: via: %w", ErrInvalid)
	}
	return b.add(file, sel, body, Human, via)
}

func (b *Book) add(file string, sel Selection, body string, author Author, via string) (View, error) {
	file, err := cleanPath(file)
	if err != nil {
		return View{}, err
	}
	if err := b.checkText(body); err != nil {
		return View{}, err
	}
	if author != Human && author != Agent {
		return View{}, fmt.Errorf("comments: unknown author %q", author)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.docs[file]
	if d == nil {
		return View{}, ErrNotAttached
	}
	p, err := b.pin(d, sel)
	if err != nil {
		return View{}, err
	}
	raw, err := b.newID("c_", func(s string) bool { return b.comments[ID(s)] != nil })
	if err == nil {
		err = b.commit(&record{Ev: evCreated, ID: ID(raw), Path: file, Body: body, Author: author, Via: via, Anchor: &p.anchor, Pos: &p.pos})
	}
	if err != nil {
		if !p.gone {
			d.buf.RemoveMarker(p.mark.ID)
		}
		return View{}, err
	}
	id := ID(raw)
	if p.gone {
		d.lost[id] = placement{reason: ReasonTextDeleted}
	} else {
		d.marks[id] = p.mark.ID
	}
	return b.view(b.comments[id]), nil
}

// Reattach is the human putting a comment (usually an orphaned one) on a new
// range of its attached file, given like Add's. The quote becomes the text
// of that range at sel.Rev. If that text has been deleted since, Reattach
// refuses with ErrRange and changes nothing.
func (b *Book) Reattach(id ID, sel Selection) (View, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.comments[id]
	if c == nil {
		return View{}, ErrNotFound
	}
	if c.Base != nil {
		return View{}, fmt.Errorf("%w: a comment on removed lines cannot be put on the file's text", ErrState)
	}
	d := b.docs[c.Path]
	if d == nil {
		return View{}, ErrNotAttached
	}
	p, err := b.pin(d, sel)
	if err != nil {
		return View{}, err
	}
	if p.gone {
		return View{}, fmt.Errorf("%w: the selected text has been deleted since", ErrRange)
	}
	if err := b.commit(&record{Ev: evReanchored, ID: id, Anchor: &p.anchor, Pos: &p.pos}); err != nil {
		d.buf.RemoveMarker(p.mark.ID)
		return View{}, err
	}
	if old, ok := d.marks[id]; ok {
		d.buf.RemoveMarker(old)
	}
	delete(d.lost, id)
	d.marks[id] = p.mark.ID
	return b.view(b.comments[id]), nil
}

// AttachReport lists what Attach did with the file's comments.
type AttachReport struct {
	Placed   []ID
	Orphaned []ID
}

// Attach connects the file at path to its open buffer and places the file's
// comments in it by the rules in the package documentation. It writes
// nothing to the journal.
func (b *Book) Attach(file string, buf *buffer.Buffer) (AttachReport, error) {
	file, err := cleanPath(file)
	if err != nil {
		return AttachReport{}, err
	}
	if buf == nil {
		return AttachReport{}, fmt.Errorf("comments: nil buffer")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.docs[file] != nil {
		return AttachReport{}, ErrAttached
	}
	for range attachTries {
		d := &doc{buf: buf, marks: map[ID]marker.ID{}, lost: map[ID]placement{}}
		snap := buf.Snapshot()
		text := snap.Text().String()
		hash := d.fileHash(snap)
		var rep AttachReport
		for _, id := range b.order {
			c := b.comments[id]
			if c.Path != file || c.Base != nil {
				continue
			}
			pl := place(text, hash, c)
			if pl.ok && c.Anchor.QuoteLen > 0 && (c.Saved == nil || c.Saved.FileHash != hash) && !beside(text, pl.start, pl.end, c.Anchor) {
				pl = placement{reason: ReasonQuoteNotFound} // the same text somewhere else is not that line
			}
			if pl.ok {
				mk, err := buf.AddMarker(lineSpec(snap.Text(), pl.start, pl.end, c.Anchor.Line))
				if err == nil {
					d.marks[id] = mk.ID
					rep.Placed = append(rep.Placed, id)
					continue
				}
				pl = placement{reason: ReasonQuoteNotFound}
			}
			d.lost[id] = pl
			rep.Orphaned = append(rep.Orphaned, id)
		}
		if buf.Snapshot().Rev() == snap.Rev() {
			b.docs[file] = d
			return rep, nil
		}
		for _, mid := range d.marks {
			buf.RemoveMarker(mid)
		}
	}
	return AttachReport{}, ErrBusy
}

// Detach removes the file's markers from its buffer and forgets the buffer.
// It does not write a checkpoint: call Checkpoint after a save.
func (b *Book) Detach(file string) error {
	file, err := cleanPath(file)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.docs[file]
	if d == nil {
		return ErrNotAttached
	}
	for _, mid := range d.marks {
		d.buf.RemoveMarker(mid)
	}
	delete(b.docs, file)
	return nil
}

// Checkpoint records where the file's comments are in snap, a snapshot of
// the attached buffer whose text is what was written to disk (nil means the
// current one). Call it after each successful save: it is what lets Attach
// put comments back exactly, including ones whose text has changed.
func (b *Book) Checkpoint(file string, snap *buffer.Snapshot) error {
	file, err := cleanPath(file)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.docs[file]
	if d == nil {
		return ErrNotAttached
	}
	if snap == nil {
		snap = d.buf.Snapshot()
	}
	text := snap.Text()
	rec := &record{Ev: evAnchored, Path: file, Hash: hashRope(text, 0, text.Len())}
	for _, id := range b.order {
		mid, ok := d.marks[id]
		if !ok {
			continue
		}
		mk, ok := snap.Marker(mid)
		if !ok {
			continue // added after snap; it keeps the position it was created with
		}
		c := b.comments[id]
		a, z := rangeOf(mk, c.Anchor)
		gone := mk.Deleted || lost(text, mk, c.Anchor) // as the open Book says it (viewSnap)
		pos := SavedPos{Start: a, End: z, Orphaned: gone}
		if !gone && !holdsQuote(text, a, z, c.Anchor) {
			pos.Cur = fingerprintOf(text.Slice(a, z).String())
		}
		rec.Marks = append(rec.Marks, savedMark{ID: id, SavedPos: pos})
	}
	if len(rec.Marks) == 0 {
		return nil
	}
	return b.commit(rec)
}

// Rename moves every comment of the file at from to the path to.
func (b *Book) Rename(from, to string) error {
	from, err := cleanPath(from)
	if err != nil {
		return err
	}
	if to, err = cleanPath(to); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if from == to {
		return nil
	}
	if b.docs[to] != nil {
		return ErrAttached
	}
	for _, c := range b.comments {
		if c.Path == to && c.Base == nil {
			return fmt.Errorf("%w: %q already has comments", ErrPath, to)
		}
	}
	if err := b.commit(&record{Ev: evMoved, Path: from, To: to}); err != nil {
		return err
	}
	if d := b.docs[from]; d != nil {
		delete(b.docs, from)
		b.docs[to] = d
	}
	return nil
}

// view computes what is known about c now. b.mu is held.
func (b *Book) view(c *Comment) View {
	v, _ := b.viewSnap(c)
	return v
}

// viewSnap is view, and the snapshot Start and End refer to (nil when they
// are not set).
func (b *Book) viewSnap(c *Comment) (View, *buffer.Snapshot) {
	v := View{Comment: *c, Status: Unchecked}
	v.Notes = append([]Note(nil), c.Notes...)
	v.Saved = copySaved(c.Saved)
	if c.State == Sent {
		if bt := b.batches[c.Batch]; bt != nil {
			v.Delivery = bt.Delivery
		}
	}
	if c.Base != nil {
		return b.baseView(c, v), nil
	}
	d := b.docs[c.Path]
	if d == nil {
		if c.Saved != nil && c.Saved.Orphaned {
			v.Status, v.Reason = Orphaned, ReasonTextDeleted
		}
		return v, nil
	}
	if pl, ok := d.lost[c.ID]; ok {
		v.Status, v.Reason = Orphaned, pl.reason
		return v, nil
	}
	mid, ok := d.marks[c.ID]
	if !ok {
		v.Status, v.Reason = Orphaned, ReasonQuoteNotFound
		return v, nil
	}
	snap := d.buf.Snapshot()
	mk, ok := snap.Marker(mid)
	if !ok || mk.Deleted || lost(snap.Text(), mk, c.Anchor) {
		v.Status, v.Reason = Orphaned, ReasonTextDeleted
		return v, nil
	}
	text := snap.Text()
	a, z := rangeOf(mk, c.Anchor)
	v.Start, v.End, v.Rev = a, z, uint64(snap.Rev())
	v.Now = linesOf(text, a, z)
	switch {
	case !holdsQuote(text, a, z, c.Anchor):
		v.Status = Changed
	case v.Now != c.Anchor.Lines:
		v.Status = Moved
	default:
		v.Status = Current
	}
	return v, snap
}

// rangeOf is the range mk holds for anchor: a point for an empty line.
func rangeOf(mk marker.Mark, anchor Anchor) (a, z int) {
	if anchor.Line {
		return mk.Start, mk.Start
	}
	return mk.Start, mk.End
}

// lost reports a range emptied piece by piece, or an empty line no longer one.
func lost(text rope.Rope, mk marker.Mark, anchor Anchor) bool {
	if mk.Start == mk.End || !anchor.Line {
		return mk.Start == mk.End && (anchor.QuoteLen > 0 || anchor.Line)
	}
	l := text.OffsetToPoint(mk.Start).Line
	return text.LineStart(l) != mk.Start || text.LineEnd(l) != mk.Start
}

// Get returns the comment with id.
func (b *Book) Get(id ID) (View, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.comments[id]
	if c == nil {
		return View{}, false
	}
	return b.view(c), true
}

// GetSnap returns the comment with id and, while its file is attached, the
// snapshot of the buffer its view was read from (View.Rev): one reading, so
// a caller checking the view against other text never mixes two moments.
// The snapshot is nil when the file is not attached or the place is lost.
func (b *Book) GetSnap(id ID) (View, *buffer.Snapshot, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.comments[id]
	if c == nil {
		return View{}, nil, false
	}
	v, snap := b.viewSnap(c)
	return v, snap, true
}

// CutQuote cuts s as a batch item's "now reads" text is cut (Item.NowText,
// NowTail): whole up to Options.MaxQuote, else its head and tail.
func (b *Book) CutQuote(s string) (head, tail string) { return cutQuote(s, b.opts.MaxQuote) }

// List returns every comment on a file's text in creation order, or those
// of one file if file is not empty. Comments on removed lines (AddBase) are
// not in it, since their ranges are not of the file: ListBase lists them.
func (b *Book) List(file string) []View {
	if file != "" {
		file, _ = cleanPath(file)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []View
	for _, id := range b.order {
		if c := b.comments[id]; c.Base == nil && (file == "" || c.Path == file) {
			out = append(out, b.view(c))
		}
	}
	return out
}

// Candidates returns every exact occurrence of the comment's quote in its
// attached file now (at most 65), for a human choosing where to Reattach.
// It proposes; it attaches nothing.
func (b *Book) Candidates(id ID) ([]Range, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.comments[id]
	if c == nil {
		return nil, ErrNotFound
	}
	if c.Base != nil {
		return nil, fmt.Errorf("%w: a comment on removed lines has no place in the file's text", ErrState)
	}
	d := b.docs[c.Path]
	if d == nil {
		return nil, ErrNotAttached
	}
	if c.Anchor.QuoteLen == 0 {
		return nil, nil
	}
	text := d.buf.Snapshot().Text().String()
	var out []Range
	for _, p := range findAll(text, c.Anchor.Quote, c.Anchor.QuoteLen, c.Anchor.QuoteHash) {
		out = append(out, Range{p, p + c.Anchor.QuoteLen})
	}
	return out, nil
}

func (b *Book) mutate(id ID, f func(c *Comment) (*record, error)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.comments[id]
	if c == nil {
		return ErrNotFound
	}
	rec, err := f(c)
	if err != nil || rec == nil {
		return err
	}
	rec.ID = id
	return b.commit(rec)
}

// EditBody replaces the body of an open comment. A sent or resolved comment
// is changed with FollowUp instead (ErrState).
//
// A draft already longer than MaxBody (another writer's) may be edited to
// any length up to its own: shortened, never grown past the limit.
func (b *Book) EditBody(id ID, body string) error {
	err := b.checkText(body)
	if err != nil && !errors.Is(err, ErrTooLong) {
		return err
	}
	return b.mutate(id, func(c *Comment) (*record, error) {
		if c.State != Open {
			return nil, ErrState
		}
		if err != nil && len(body) > len(c.Body) {
			return nil, err
		}
		return &record{Ev: evEdited, Body: body}, nil
	})
}

// FollowUp adds a human note to a comment and, if it was sent or resolved,
// reopens it, so the next batch carries the comment with its notes.
func (b *Book) FollowUp(id ID, text string) error {
	if err := b.checkText(text); err != nil {
		return err
	}
	return b.mutate(id, func(c *Comment) (*record, error) {
		return &record{Ev: evNote, Note: &Note{Author: Human, Text: text, At: b.opts.Now().UTC()}}, nil
	})
}

// Resolve marks a comment resolved. It is the human's act.
func (b *Book) Resolve(id ID) error {
	return b.mutate(id, func(c *Comment) (*record, error) {
		if c.State == Resolved {
			return nil, nil
		}
		return &record{Ev: evResolved}, nil
	})
}

// Reopen returns a sent or resolved comment to Open and clears its outcome.
// Its notes stay.
func (b *Book) Reopen(id ID) error {
	return b.mutate(id, func(c *Comment) (*record, error) {
		if c.State == Open {
			return nil, nil
		}
		return &record{Ev: evReopened}, nil
	})
}

// SetExcluded keeps an open comment out of (or lets it back into) the next
// batch.
func (b *Book) SetExcluded(id ID, excluded bool) error {
	return b.mutate(id, func(c *Comment) (*record, error) {
		if c.Excluded == excluded {
			return nil, nil
		}
		return &record{Ev: evExcluded, Flag: excluded}, nil
	})
}

// Delete discards a comment for good. It is the human's act; nothing else in
// this package removes a comment.
func (b *Book) Delete(id ID) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.comments[id]
	if c == nil {
		return ErrNotFound
	}
	file := c.Path
	if err := b.commit(&record{Ev: evDeleted, ID: id}); err != nil {
		return err
	}
	if d := b.docs[file]; d != nil {
		if mid, ok := d.marks[id]; ok {
			d.buf.RemoveMarker(mid)
			delete(d.marks, id)
		}
		delete(d.lost, id)
	}
	if d := b.bases[file]; d != nil {
		delete(d.places, id)
	}
	return nil
}

// Compact rewrites the journal as one record per comment and batch. The
// Book is unchanged; a crash leaves either the old journal or the new one.
func (b *Book) Compact() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if len(b.report.Skipped) > 0 {
		return ErrSkipped
	}
	now := b.opts.Now().UTC()
	var recs [][]byte
	add := func(rec *record) error {
		rec.V, rec.T = recordVersion, now
		line, err := json.Marshal(rec)
		recs = append(recs, line)
		return err
	}
	for _, id := range b.order {
		if err := add(&record{Ev: evComment, Comment: b.comments[id]}); err != nil {
			return err
		}
	}
	for _, id := range b.border {
		if err := add(&record{Ev: evBatch, Batch: b.batches[id]}); err != nil {
			return err
		}
	}
	if err := b.j.Rewrite(recs); err != nil {
		return fmt.Errorf("comments: sidecar: %w", err)
	}
	return nil
}

// ErrSkipped is returned by Compact when the journal holds records that Open
// skipped: rewriting would drop them.
var ErrSkipped = errors.New("comments: journal has skipped records; not rewriting it")
