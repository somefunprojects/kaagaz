package reviewcomp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Added and removed lines, one definition (R117 A; the owner, 2026-12-02:
// "red gets marked for removed but green doesnt for added"): a file's
// added wash and bars, and the removed rows of every live excerpt of it,
// come from ONE whole-file line diff of its base text and its buffer's
// text now, unsaved edits included, whichever item shows the lines. The
// smart layer (items, parts, focuses) only places the windows; it never
// decides a line's tint or a removed row (fileTint).
//
// The base text is the change set's base bytes (the load's read of the
// blob at the one base commit it resolved: R117's pinned base), or the
// file as saved for a file the change set has no change of (a ghost's); a
// file the change set did not hold (too large) is read through
// Options.Base (git's blob at the same commit) off the UI goroutine. Both sides are compared without
// a byte order mark and with each CR LF as LF, so a change of line
// endings or of the mark alone paints no line: it is said on the file's
// header instead (fileTint.badge).
//
// The diff is made in the frame when it is cheap (the file small, or the
// edits since its last diff few); else off the UI goroutine, and until it
// lands for the revision on the screen the file's items say "loading…"
// (SettleTints at bind, view.TextItem.Loading at paint). A file with no
// base text to diff (git cannot give it and the change set does not hold
// it; not UTF-8) is painted by its parts, as before R117.
//
// A diff that is not exact is never painted in the frame (MaxCost ran out:
// it is made off the UI goroutine, with no bound). Off it, an inexact diff
// is a diffcore bug, never painted by the parts (R117 A): a verified
// fallback (Fallback set, Coarse) is painted, with "diff approximate" on
// the head (it paints every changed line, maybe unchanged ones too); no
// diff at all (an error, a panic) paints every line of the file put in, no
// removed row, with "diff failed" (failedRes). Both are of one revision:
// the next edit diffs again.

const (
	// tintSyncMax: a file whose base and buffer together are this many
	// bytes or fewer is diffed in the frame.
	tintSyncMax = 128 << 10
	// tintEditMax, tintFileMax: a larger file, up to tintFileMax, is
	// diffed in the frame first, and again when the edits since its last
	// diff are this many bytes or fewer (an 8k-line file with a few hunks
	// diffs in about 1 ms, 30k lines in 3; tintSyncCost bounds the rest).
	tintEditMax = 4 << 10
	tintFileMax = 4 << 20
	// tintSyncCost bounds a diff in the frame (diffcore.Options.MaxCost):
	// past it (a coarse diff would paint unchanged lines), the diff is made
	// off the UI goroutine, exact.
	tintSyncCost = 1 << 21
	// tintFrameMax is the bytes diffed in a frame, every file together.
	tintFrameMax = 2 << 20
	// TintBaseMax is the largest base text read for the paint.
	TintBaseMax = 32 << 20
	// keyRemoved is added to a removed block's base line to make its key
	// (an excerpt's own blocks are keyed from 1 by focus).
	keyRemoved = 1 << 40
	// keyRemovedMore is added to a cut removed block's base line to key
	// the note under it ("⋯ N more removed lines", a control).
	keyRemovedMore = 1 << 41
	// tintRemovedMax is the tallest removed block shown whole; a taller one
	// (a file rewritten, most of it deleted) shows its first
	// tintRemovedShown lines and a note of how many more, so the lines put
	// in their place are on the screen beside it, not a wall of red away.
	tintRemovedMax   = 200
	tintRemovedShown = 10
)

// BaseText is where the paint reads a file's base text: git's blob of the
// base the review's load pinned (R117). Read is called off the UI
// goroutine with the change set's base path; it returns the blob's bytes
// as the object store holds them. Key names the base: a file's tint of
// another key reads its base again.
type BaseText struct {
	Key  string
	Read func(ctx context.Context, path string, max int64) ([]byte, error)
}

// tintRes is one whole-file diff of a file's base and its buffer at rev.
type tintRes struct {
	rev        buffer.Rev
	spans      [][2]int        // the buffer's added bytes (whole lines), sorted
	blocks     []view.RowBlock // the removed rows, by the buffer line they go above, sorted
	blockSpans [][2]int        // parallel to blocks: exact [start, end) byte span in raw base bytes
	blanks     [][2]int        // the buffer's bytes of blanks the change touched, drawn visibly
	badge      string          // what the diff paints no line of: line endings, the byte order mark
}

// blockSpan returns the raw base byte span [start, end) and uncut row count of
// the diff block with key, if present in r.
func (r *tintRes) blockSpan(key uint64) (span [2]int, fullRows int, ok bool) {
	i := sort.Search(len(r.blocks), func(i int) bool { return r.blocks[i].Key >= key })
	if i < len(r.blocks) && r.blocks[i].Key == key {
		return r.blockSpans[i], len(r.blocks[i].Lines), true
	}
	return [2]int{}, 0, false
}

// fileKey names a file in tint and FileChange indexes, distinguishing a
// deleted file's old path from a live file at the same path.
type fileKey struct {
	path    string
	deleted bool
}

// fileTint is the paint of one file: its base and its last whole-file
// diff. UI goroutine, but job.
type fileTint struct {
	file  fileKey               // the file's Buffers' name (or OldPath when deleted)
	owned bool                  // true when reviewcomp owns and closes the Document key
	fc    *changeset.FileChange // the change it is of (nil: none, a ghost's)
	key   string                // the base it reads (BaseText.Key and path); "": the bytes given
	disk  string                // a file with no change: the file as saved, its base (no reader)

	base    []byte // the base, a BOM and CR LF taken out (norm); nil till read
	baseIn  bool   // base is read
	baseBOM bool   // the base had a byte order mark
	baseCRs []int  // where base had a CR before LF (offsets of the LF in base)
	read    func(ctx context.Context) ([]byte, error)
	// noBase: there is no base text to diff (unreadable, not UTF-8 text):
	// the file is painted by its parts. Final.
	noBase bool

	res       *tintRes     // the last diff
	asked     buffer.Rev   // the newest revision asked for
	unknown   bool         // the diff of the newest snapshot asked for is not known
	job       *tintJob     // the diff under way off the UI goroutine
	said      bool         // unknown, as the items were last made (bind)
	saidBadge string       // the badge, as the file's head was last made
	open      map[int]bool // removed runs shown whole though tall, by base line (OpenRemoved)

	budget *tintBudget // the source's, shared by its tints

	ctx    context.Context
	wake   func()
	report func(what string, r any, stack []byte)
}

// tintBudget is the bytes diffed on the UI goroutine left this frame, one
// budget for every file. SettleTints begins each frame (framed); a source
// no frame settles gives each diff its own.
type tintBudget struct {
	left   int
	framed bool
}

func (b *tintBudget) take(n int) bool {
	if b == nil || !b.framed {
		return n <= tintFrameMax
	}
	if n > b.left {
		return false
	}
	b.left -= n
	return true
}

// tintJob is a diff of the whole file at rev off the UI goroutine, the
// base read first when it is not yet; cancel stops it (a tint dropped or
// replaced).
type tintJob struct {
	rev    buffer.Rev
	res    atomic.Pointer[tintRes]
	base   atomic.Pointer[[]byte] // the base read, as read
	noBase atomic.Bool            // no base text to diff
	done   atomic.Bool
	ctx    context.Context
	cancel context.CancelFunc
}

// stop cancels the tint's diff under way, if any.
func (t *fileTint) stop() {
	if t != nil && t.job != nil {
		t.job.cancel()
		t.job = nil
	}
}

// release cancels t's in-flight diff and closes d when reviewcomp owns it.
func (t *fileTint) release(d *view.Document) {
	if t == nil {
		return
	}
	t.stop()
	if t.owned && d != nil {
		d.Close()
	}
}

// putTint inserts d -> t into tints and indexes it in byFile in O(1).
func putTint(tints *map[*view.Document]*fileTint, byFile *map[fileKey][]*view.Document, d *view.Document, t *fileTint) {
	if *tints == nil {
		*tints = map[*view.Document]*fileTint{}
	}
	if old := (*tints)[d]; old != nil && (t == nil || old.file != t.file) {
		unindexTint(*byFile, d, old.file)
	}
	(*tints)[d] = t
	if t != nil && t.file.path != "" {
		if *byFile == nil {
			*byFile = map[fileKey][]*view.Document{}
		}
		if ds := (*byFile)[t.file]; !slices.Contains(ds, d) {
			(*byFile)[t.file] = append(ds, d)
		}
	}
}

func delTint(tints map[*view.Document]*fileTint, byFile map[fileKey][]*view.Document, d *view.Document) {
	if t := tints[d]; t != nil {
		unindexTint(byFile, d, t.file)
	}
	delete(tints, d)
}

func unindexTint(byFile map[fileKey][]*view.Document, d *view.Document, fk fileKey) {
	ds := byFile[fk]
	for i, x := range ds {
		if x == d {
			ds[i] = ds[len(ds)-1]
			ds = ds[:len(ds)-1]
			if len(ds) == 0 {
				delete(byFile, fk)
			} else {
				byFile[fk] = ds
			}
			return
		}
	}
}

// bom is the UTF-8 byte order mark: a buffer holds a file's text without
// it (buffer.Format.BOM).
var bom = []byte("\xef\xbb\xbf")

// lfOnly is changeset.LFOnly.
func lfOnly(b []byte) ([]byte, []int) { return changeset.LFOnly(b) }

// crLines is changeset.CRLines: in b (lfOnly's) a lone CR then an LF
// reads to bytetext as one CR LF; in the result a line's bytes hang on
// that line alone.
func crLines(b []byte) ([]byte, []int) { return changeset.CRLines(b) }

// setBase takes the base's bytes as read: false if they are no text to
// diff (binary by changeset.IsBinary on raw bytes, or not valid UTF-8 for
// a UTF-8 buffer diff).
func (t *fileTint) setBase(raw []byte) bool {
	t.baseIn = true
	if changeset.IsBinary(raw) {
		t.noBase = true
		return false
	}
	t.baseBOM = bytes.HasPrefix(raw, bom)
	raw = bytes.TrimPrefix(raw, bom)
	if !utf8.Valid(raw) {
		t.noBase = true
		return false
	}
	t.base, t.baseCRs = lfOnly(raw)
	if t.base == nil {
		t.base = []byte{}
	}
	return true
}

// testDiff, set by tests only, stands in for diffcore.Diff: a diff that
// fails its own Verify, or panics, is a diffcore bug no input makes.
var testDiff atomic.Pointer[func(context.Context, *bytetext.Text, *bytetext.Text, diffcore.Options) (diffcore.Result, error)]

// Head badges of a diff that is not exact (R117 A).
const (
	badgeApprox = "diff approximate"
	badgeFailed = "diff failed"
)

// diffFile is the whole-file diff of base (norm, crs: lfOnly's) and snap's
// text. cost > 0 bounds the diff's work: past it, nil (a coarse diff is
// never painted in the frame). cost 0 (off the UI goroutine): a diff that
// is not exact is painted, badged badgeApprox. nil also when ctx is done
// or there is no diff (land paints failedRes).
func diffFile(ctx context.Context, base []byte, baseBOM bool, baseCRs []int, snap *buffer.Snapshot, cost int64) *tintRes {
	text := snap.Text()
	now, crs := lfOnly([]byte(text.String()))
	res := &tintRes{rev: snap.Rev()}
	var hs []diffcore.Hunk
	approx := false
	switch {
	case len(base) == 0 && len(now) == 0:
	case len(base) == 0: // every line put in: no diff to make
		hs = []diffcore.Hunk{{TargetOff: 0, New: now}}
	case len(now) == 0 && cost > 0: // deleted file in frame: every base line removed
		hs = []diffcore.Hunk{{BaseOff: 0, Old: base}}
	default:
		o := diffcore.Options{MaxCost: cost, InnerMaxBytes: -1}
		if cost == 0 && (len(base) > 1<<20 || len(now) > 1<<20) {
			o.Algorithm = diffcore.Myers // the review's rule for big files (changeset.DiffText)
		}
		diff := diffcore.Diff
		if f := testDiff.Load(); f != nil {
			diff = *f
		}
		// line model: the review's (bytetext), a lone CR ends a line
		eb, bLFs := crLines(base)
		en, nLFs := crLines(now)
		r, err := diff(ctx, bytetext.New(eb), bytetext.New(en), o)
		if err != nil || cost > 0 && (r.Fallback != nil || r.Precision != diffcore.Exact) {
			return nil
		}
		approx = r.Fallback != nil || r.Precision != diffcore.Exact
		hs = r.Hunks
		if bLFs != nil || nLFs != nil { // back to offsets and bytes of base and now
			for i := range hs {
				h := &hs[i]
				b0, b1 := h.BaseOff-sort.SearchInts(bLFs, h.BaseOff), h.BaseOff+len(h.Old)-sort.SearchInts(bLFs, h.BaseOff+len(h.Old))
				n0, n1 := h.TargetOff-sort.SearchInts(nLFs, h.TargetOff), h.TargetOff+len(h.New)-sort.SearchInts(nLFs, h.TargetOff+len(h.New))
				h.BaseOff, h.Old, h.TargetOff, h.New = b0, base[b0:b1], n0, now[n0:n1]
			}
		}
	}
	// buf is an offset of now in the buffer's text: the CRs taken out
	// before it put back
	buf := func(x int) int { return x + sort.SearchInts(crs, x) }
	// baseOff maps an offset in base (after BOM strip and lfOnly) back to
	// its exact byte offset in the raw base bytes.
	bomOff := 0
	if baseBOM {
		bomOff = len(bom)
	}
	baseOff := func(x int) int { return bomOff + x + sort.SearchInts(baseCRs, x) }
	b0, n0 := 0, 0 // the start of the text both have since the last hunk
	eol := false
	for _, h := range hs {
		eol = eol || !sameCRs(baseCRs, crs, b0, h.BaseOff, n0, h.TargetOff)
		t0 := buf(h.TargetOff)
		t1 := buf(h.TargetOff + len(h.New))
		if t1 > t0 {
			res.spans = append(res.spans, [2]int{t0, t1})
		}
		var o, n [][2]int
		if cost > 0 && len(h.New) == 0 && len(h.Old) > 0 {
			_, o = shownBlanks(nil, h.Old) // single-pass trailing blanks for in-frame deletes
		} else {
			o, n = shownBlanks(h.Old, h.New)
		}
		for _, r := range n {
			res.blanks = append(res.blanks, [2]int{buf(h.TargetOff + r[0]), buf(h.TargetOff + r[1])})
		}
		if len(h.Old) > 0 {
			rows := cutLinesLF(h.Old)
			blk := view.RowBlock{Key: keyRemoved + uint64(h.Base.Start), Line: text.OffsetToPoint(t0).Line, Lines: rows, BaseLine: h.Base.Start}
			if len(o) > 0 {
				blk.Blanks = rowBlanks(h.Old, len(rows), o)
			}
			// a lone CR ends a row (cutLinesLF), where reviewdoc.ShownBlanks
			// takes it as content: the blanks before it trail its row, drawn
			// visibly as a trailing blank before a "\n" is
			at := 0
			for k, row := range rows {
				end := at + len(row)
				if end < len(h.Old) && h.Old[end] == '\r' {
					if ts := reviewdoc.TrailStart([]byte(row)); ts < len(row) {
						if blk.Blanks == nil {
							blk.Blanks = make([][][2]int, len(rows))
						}
						if !slices.Contains(blk.Blanks[k], [2]int{ts, len(row)}) {
							blk.Blanks[k] = append(blk.Blanks[k], [2]int{ts, len(row)})
						}
					}
				}
				at = end + 1
			}
			res.blocks = append(res.blocks, blk)
			res.blockSpans = append(res.blockSpans, [2]int{baseOff(h.BaseOff), baseOff(h.BaseOff + len(h.Old))})
		}
		b0, n0 = h.BaseOff+len(h.Old), h.TargetOff+len(h.New)
	}
	eol = eol || !sameCRs(baseCRs, crs, b0, len(base), n0, len(now))
	switch bomChanged := (len(now) > 0 || len(base) == 0) && baseBOM != snap.Format().BOM; {
	case eol && bomChanged:
		res.badge = "line endings and byte order mark changed"
	case eol:
		res.badge = "line endings changed"
	case bomChanged:
		res.badge = "byte order mark changed"
	}
	if approx {
		res.badge = strings.TrimSuffix(badgeApprox+", "+res.badge, ", ")
	}
	if ctx.Err() != nil {
		return nil
	}
	return res
}

// failedRes is the paint of snap when its file has no diff (diffcore found
// none that passes its Verify, or panicked): every line put in, no removed
// row, badged badgeFailed.
func failedRes(snap *buffer.Snapshot) *tintRes {
	res := &tintRes{rev: snap.Rev(), badge: badgeFailed}
	if n := snap.Text().Len(); n > 0 {
		res.spans = [][2]int{{0, n}}
	}
	return res
}

// shownBlanks is reviewdoc.ShownBlanks of a hunk's sides; of lines only
// put in (a new file), each line's trailing blanks, found in one pass
// without its copies (an added file of thousands of lines is diffed in the
// frame, R102).
func shownBlanks(old, new []byte) (o, n [][2]int) {
	if len(old) > 0 || !slices.ContainsFunc(new, func(c byte) bool { return c != ' ' && c != '\t' && c != '\n' && c != '\r' }) {
		return reviewdoc.ShownBlanks(old, new)
	}
	for s := 0; s < len(new); {
		e, next := len(new), len(new)
		if i := bytes.IndexByte(new[s:], '\n'); i >= 0 {
			e, next = s+i, s+i+1
			if e > s && new[e-1] == '\r' {
				e--
			}
		}
		t := e
		for t > s && (new[t-1] == ' ' || new[t-1] == '\t') {
			t--
		}
		if t < e {
			n = append(n, [2]int{t, e})
		}
		s = next
	}
	return nil, n
}

// sameCRs reports whether base [b0, b1) and now [n0, n1), the same bytes,
// had CRs before the same LFs (bcrs, ncrs: lfOnly's).
func sameCRs(bcrs, ncrs []int, b0, b1, n0, n1 int) bool {
	i, _ := slices.BinarySearch(bcrs, b0)
	j, _ := slices.BinarySearch(ncrs, n0)
	for {
		bi, nj := i < len(bcrs) && bcrs[i] < b1, j < len(ncrs) && ncrs[j] < n1
		if bi != nj {
			return false
		}
		if !bi {
			return true
		}
		if bcrs[i]-b0 != ncrs[j]-n0 {
			return false
		}
		i, j = i+1, j+1
	}
}

// rowBlanks is rs (byte ranges of old, sorted) per row of old's n rows,
// each in its row's bytes (view.RowBlock.Blanks).
func rowBlanks(old []byte, n int, rs [][2]int) [][][2]int {
	out := make([][][2]int, n)
	at, k := 0, 0
	for i := 0; i < n && at <= len(old); i++ {
		end := len(old) // a row's bytes and its terminator, as cutLinesLF cuts
		if j := bytes.IndexAny(old[at:], "\r\n"); j >= 0 {
			end = at + j + 1
		}
		for k < len(rs) && rs[k][1] <= at {
			k++
		}
		for m := k; m < len(rs) && rs[m][0] < end; m++ {
			if a, z := max(rs[m][0], at), min(rs[m][1], end); a < z {
				out[i] = append(out[i], [2]int{a - at, z - at})
			}
		}
		at = end
	}
	return out
}

// edits is the bytes the buffer's entries since rev changed, up to past
// most (more: as many as asked).
func edits(snap *buffer.Snapshot, rev buffer.Rev, most int) int {
	n := 0
	for en := range snap.Entries(rev) {
		for _, e := range en.Changes.Edits() {
			n += e.End - e.Start + len(e.Text)
		}
		if n > most {
			break
		}
	}
	return n
}

// diffAt is the diff of snap: the last one, one that landed, or one made
// now in the frame when it is cheap; nil while it is not known (a diff
// under way off the UI goroutine is started) and for an older snapshot
// than the newest asked for.
func (t *fileTint) diffAt(snap *buffer.Snapshot) *tintRes {
	if t.noBase {
		return nil
	}
	rev := snap.Rev()
	if rev < t.asked {
		return nil // nothing is said of an older snapshot: a newer one asks
	}
	t.asked = rev
	if r := t.res; r != nil && r.rev == rev {
		return r
	}
	t.land(snap)
	if t.noBase {
		t.unknown = false
		return nil
	}
	if r := t.res; r != nil && r.rev == rev {
		t.unknown = false
		return r
	}
	if t.baseIn && (t.job == nil || t.job.rev != rev) && t.cheap(snap) { // not again once it went off the UI goroutine
		r := failedRes(snap) // as it stands if the diff panics: that revision's failure, as the job's
		safego.Run(tintWhat, t.onPanic(), func() {
			r = diffFile(context.Background(), t.base, t.baseBOM, t.baseCRs, snap, tintSyncCost)
		})
		if r != nil {
			t.stop()
			t.res, t.unknown = r, false
			return r
		}
	}
	t.unknown = true
	t.start(snap)
	return nil
}

// cheap reports whether snap's diff is made in the frame (and takes it
// from the frame's budget).
func (t *fileTint) cheap(snap *buffer.Snapshot) bool {
	n := len(t.base) + snap.Text().Len()
	switch {
	case len(t.base) == 0: // all put in (a new file): nothing to diff
		return true
	case n <= tintSyncMax:
	case n <= tintFileMax && (t.res == nil || edits(snap, t.res.rev, tintEditMax) <= tintEditMax):
	default:
		return false
	}
	return t.budget.take(n)
}

// land takes the job that ended: its base, and its diff when it is of
// snap (an older one is let go: the next is made).
func (t *fileTint) land(snap *buffer.Snapshot) {
	rev := snap.Rev()
	j := t.job
	if j == nil || !j.done.Load() {
		return
	}
	t.job = nil
	if b := j.base.Load(); b != nil && !t.baseIn {
		t.setBase(*b)
	}
	if j.noBase.Load() {
		t.noBase = true
		return
	}
	res := j.res.Load()
	switch {
	case res == nil && j.rev == rev:
		// no diff (an error, a panic): the whole file put in, never
		// "loading…" for good; the next revision diffs again
		t.res = failedRes(snap)
	case res != nil && res.rev == rev:
		t.res = res
	}
}

// tintWhat names a tint's diff in a report of its panic.
const tintWhat = "reviewcomp: a file's added and removed lines"

// onPanic is the report of a panic in t's diff: the source's, or the
// review's service down.
func (t *fileTint) onPanic() func(what string, r any, stack []byte) {
	if t.report != nil {
		return t.report
	}
	return func(what string, r any, stack []byte) { safego.ServiceDown("review", what, r, stack) }
}

// start diffs the whole file at snap off the UI goroutine, reading the
// base first when it is not yet, unless that is under way.
func (t *fileTint) start(snap *buffer.Snapshot) {
	if t.job != nil && t.job.rev == snap.Rev() {
		return
	}
	t.stop() // of an older revision
	ctx := t.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	j := &tintJob{rev: snap.Rev(), ctx: ctx, cancel: cancel}
	t.job = j
	baseIn, base, baseBOM, baseCRs, read, wake := t.baseIn, t.base, t.baseBOM, t.baseCRs, t.read, t.wake
	safego.Go(tintWhat, t.onPanic(), func() {
		defer func() {
			cancel()
			j.done.Store(true)
			if wake != nil {
				wake()
			}
		}()
		if !baseIn {
			raw, err := read(ctx)
			if err != nil {
				if ctx.Err() == nil {
					j.noBase.Store(true)
				}
				return
			}
			j.base.Store(&raw)
			var tb fileTint
			if !tb.setBase(raw) {
				j.noBase.Store(true)
				return
			}
			base, baseBOM, baseCRs = tb.base, tb.baseBOM, tb.baseCRs
		}
		if r := diffFile(ctx, base, baseBOM, baseCRs, snap, 0); r != nil {
			j.res.Store(r)
		}
	})
}

// at is the added bytes of the buffer in snap (whole lines of the diff):
// none while the diff is not known, and of an older snapshot than the
// newest asked for.
func (t *fileTint) at(snap *buffer.Snapshot) [][2]int {
	if r := t.diffAt(snap); r != nil {
		return r.spans
	}
	return nil
}

// loading reports whether the file's items paint "loading…" in snap: its
// diff is not known yet.
func (t *fileTint) loading(snap *buffer.Snapshot) bool {
	return t.diffAt(snap) == nil && !t.noBase
}

// badge is what the file's head says the diff paints no line of.
func (t *fileTint) badge() string {
	if t == nil || t.res == nil {
		return ""
	}
	return t.res.badge
}

// within appends the ranges of rs (sorted, apart) that meet [from, to],
// each as look.
func within(out []decor.Span, rs [][2]int, from, to int, look decor.Span) []decor.Span {
	i, _ := slices.BinarySearchFunc(rs, from, func(sp [2]int, off int) int { return sp[1] - off - 1 })
	for ; i < len(rs) && rs[i][0] <= to; i++ {
		if rs[i][1] > from {
			d := look
			d.From, d.To = rs[i][0], rs[i][1]
			out = append(out, d)
		}
	}
	return out
}

// tintDecor is the decoration of live excerpt lv's lines: its file's
// added lines (look on each) and the blanks of them drawn visibly, from
// the file's diff. A file with no base to diff is decorated by lv's
// focuses.
func (s *Source) tintDecor(lv *excerpt, look decor.Span) func(*buffer.Snapshot, int, int) []decor.Span {
	own := lv.Decor(look)
	return func(snap *buffer.Snapshot, from, to int) []decor.Span {
		t := s.tints[lv.Doc]
		if t == nil || t.noBase {
			if lv.X != nil {
				return own(snap, from, to)
			}
			return nil
		}
		r := t.diffAt(snap)
		if r == nil {
			return nil // "loading…" (tintLoading): nothing painted as settled
		}
		out := within(nil, r.spans, from, to, look)
		return within(out, r.blanks, from, to, decor.Span{Blanks: true})
	}
}

// tintRemoved is live excerpt lv's removed rows (mbuf.Excerpt.Removed):
// those of its file's diff on its window's lines. Where the diff has a
// focus's removed rows at the focus's line, the focus's block is painted
// (own: its key, which comments on removed lines find it by, BaseBlocks);
// a block the load did not know (removed since, by an edit) is the
// diff's. While unzoomed, a removed block wholly covered by another item's
// pure deletion(s) is skipped so pure deletions show once in their own item
// while keeping their anchor line as neighbour context, and a merged block
// spanning own part(s) and another item's adjacent removed hunk emits only
// own part(s); while zoomed, every removed row paints in place. Either, taller
// than tintRemovedMax, is cut (cutBlock) unless opened (OpenRemoved) or a
// comment is on it (KeepRemoved).
func (s *Source) tintRemoved(lv *excerpt) func(*buffer.Snapshot, int, int, []view.RowBlock) ([]view.RowBlock, bool) {
	lv.src = s
	return func(snap *buffer.Snapshot, first, last int, own []view.RowBlock) ([]view.RowBlock, bool) {
		t := s.tints[lv.Doc]
		if t == nil || t.noBase {
			return nil, false
		}
		r := t.diffAt(snap)
		if r == nil {
			return nil, false
		}
		var doc *reviewdoc.Doc
		if s.cur != nil && (lv.X == nil || !lv.X.Zoomed()) {
			doc = s.cur.Doc
		}
		emit := func(out []view.RowBlock, blk view.RowBlock, span [2]int, baseLine int) []view.RowBlock {
			if len(blk.Lines) <= tintRemovedMax || t.open[baseLine] || s.keepWhole(lv, span) {
				if s.BlockHighlight != nil {
					blk.Highlight = s.BlockHighlight(lv.Doc, blk.BaseLine, len(blk.Lines))
				}
				return append(out, blk)
			}
			cut := cutBlock(blk, baseLine)
			if s.BlockHighlight != nil {
				cut[0].Highlight = s.BlockHighlight(lv.Doc, cut[0].BaseLine, len(cut[0].Lines))
			}
			return append(out, cut...)
		}
		otherCovers := func(path string, a, b int, pureOnly bool) bool {
			if doc.OtherRemovedCovers(path, a, b, lv.cid, pureOnly) {
				return true
			}
			return t.baseBOM && a == len(bom) && doc.OtherRemovedCovers(path, 0, b, lv.cid, pureOnly)
		}
		emitOwnInMerged := func(out []view.RowBlock, span [2]int) ([]view.RowBlock, bool) {
			if doc == nil || lv.baseOf == nil || lv.baseOf.NewPath == "" || len(own) == 0 {
				return out, false
			}
			path := lv.baseOf.NewPath
			type ownMatch struct {
				blk  view.RowBlock
				span [2]int
			}
			var buf [4]ownMatch
			matches := buf[:0]
			cur, hasOther := span[0], false
			for _, o := range own {
				if o.Line < first || o.Line > last || o.Key < 1 || int(o.Key-1) >= len(lv.baseOff) {
					continue
				}
				pt := lv.part(int(o.Key - 1))
				if pt == nil || len(pt.Old) == 0 {
					continue
				}
				os := lv.baseOff[o.Key-1]
				if os == 0 && t.baseBOM {
					os = len(bom)
				}
				oe := lv.baseOff[o.Key-1] + len(pt.Old)
				if os >= oe || os < span[0] || oe > span[1] {
					continue
				}
				if os < cur {
					return out, false
				}
				if os > cur {
					if !otherCovers(path, cur, os, false) {
						return out, false
					}
					hasOther = true
				}
				cur = oe
				matches = append(matches, ownMatch{blk: o, span: [2]int{os, oe}})
			}
			if len(matches) == 0 {
				return out, false
			}
			if cur < span[1] {
				if !otherCovers(path, cur, span[1], false) {
					return out, false
				}
				hasOther = true
			}
			if !hasOther {
				return out, false
			}
			for _, m := range matches {
				out = emit(out, m.blk, m.span, m.blk.BaseLine)
			}
			return out, true
		}
		i := sort.Search(len(r.blocks), func(i int) bool { return r.blocks[i].Line >= first })
		var out []view.RowBlock
		if i > 0 && len(own) > 0 {
			// A merged diff block starting on the neighbour's line right above
			// first can carry this excerpt's own removed part at first..last
			// (e.g. a pure deletion right below a changed function footer).
			out, _ = emitOwnInMerged(out, r.blockSpans[i-1])
		}
		for j := i; j < len(r.blocks) && r.blocks[j].Line <= last; j++ {
			b := r.blocks[j]
			span := r.blockSpans[j]
			painted := b
			if k := slices.IndexFunc(own, func(o view.RowBlock) bool {
				if o.Line != b.Line || !slices.Equal(o.Lines, b.Lines) {
					return false
				}
				if o.Key >= 1 && int(o.Key-1) < len(lv.baseOff) {
					start := lv.baseOff[o.Key-1]
					if start == 0 && t.baseBOM {
						start = len(bom)
					}
					return start == span[0]
				}
				return o.BaseLine == b.BaseLine
			}); k >= 0 {
				painted = own[k]
				out = emit(out, painted, span, b.BaseLine)
				continue
			}
			if doc != nil && lv.baseOf != nil && lv.baseOf.NewPath != "" {
				if otherCovers(lv.baseOf.NewPath, span[0], span[1], true) {
					continue
				}
				if next, ok := emitOwnInMerged(out, span); ok {
					out = next
					continue
				}
			}
			out = emit(out, painted, span, b.BaseLine)
		}
		return out, true
	}
}

// cutBlock is removed block b (of base line base on) cut: its first
// tintRemovedShown rows and a note of the rest, a control (OpenRemoved).
func cutBlock(b view.RowBlock, base int) []view.RowBlock {
	more := len(b.Lines) - tintRemovedShown
	b.Lines = b.Lines[:tintRemovedShown]
	if len(b.Blanks) > tintRemovedShown {
		b.Blanks = b.Blanks[:tintRemovedShown]
	}
	note := view.RowBlock{Key: keyRemovedMore + uint64(base), Line: b.Line, Lines: []string{fmt.Sprintf("⋯ %d more removed lines", more)}, BaseLine: -1, Note: true}
	return []view.RowBlock{b, note}
}

// noRemoved is a ghost's removed rows (mbuf.Excerpt.Removed): none.
func noRemoved(*buffer.Snapshot, int, int, []view.RowBlock) ([]view.RowBlock, bool) {
	return nil, true
}

// keepWhole reports whether a comment is on removed block span [start, end)
// of lv's file (KeepRemoved): its rows are all painted, so the comment has its row.
func (s *Source) keepWhole(lv *excerpt, span [2]int) bool {
	if s.KeepRemoved == nil || lv.baseOf == nil || lv.basePath == "" || span[1] <= span[0] {
		return false
	}
	return s.KeepRemoved(lv.basePath, span[0], span[1])
}

// OpenRemoved shows whole, in every item showing it, the removed run whose
// "⋯ N more removed lines" row text item id has as key (a press on it:
// view.List.OnNote). It reports whether key is such a row; the caller
// has the items ask for their windows again (view.List.Rewindow). It stays
// open for the file's paint (its base and change), across builds.
func (s *Source) OpenRemoved(id view.ItemID, key uint64) bool {
	if key < keyRemovedMore || key >= keyRemovedMore<<1 {
		return false
	}
	lv := s.Current().liveOf(id)
	if lv == nil {
		return false
	}
	t := s.tints[lv.Doc]
	if t == nil {
		return false
	}
	if t.open == nil {
		t.open = map[int]bool{}
	}
	t.open[int(key-keyRemovedMore)] = true
	return true
}

// OpenRemovedAt is the show-more key's OpenRemoved: the cut run text item
// id paints above line (above), or above the line after it (below), in
// snap; false when there is none there, and the key goes on to grow the
// excerpt.
func (s *Source) OpenRemovedAt(id view.ItemID, snap *buffer.Snapshot, line int, above bool) bool {
	lv := s.Current().liveOf(id)
	if lv == nil || lv.Removed == nil {
		return false
	}
	win, ok := lv.Window(snap)
	if !ok {
		return false
	}
	if !above {
		line++
	}
	for _, b := range win.Blocks {
		if b.Note && b.Line == line && s.OpenRemoved(id, b.Key) {
			return true
		}
	}
	return false
}

// DiffKnown reports whether the whole-file diff for text item id is settled
// (ready, failed, no base to diff, or no tint), and whether it has a live base
// diff whose removed rows tintRemoved highlights.
func (s *Source) DiffKnown(id view.ItemID, snap *buffer.Snapshot) (known, hasBase bool) {
	cur := s.Current()
	if lv := cur.liveOf(id); lv != nil && lv.Doc != nil {
		t := s.tints[lv.Doc]
		if t == nil || t.noBase {
			return true, false
		}
		if snap == nil {
			snap = lv.Doc.Buf.Snapshot()
		}
		return !t.loading(snap), true
	}
	it := cur.ItemOf(id)
	if it == nil || it.NewPath == "" {
		return true, false
	}
	name, err := s.mb.Name(it.NewPath)
	if err != nil {
		return true, false
	}
	for _, d := range s.tintsByFile[fileKey{path: name}] {
		if t := s.tints[d]; t != nil && (t.said || t.loading(d.Buf.Snapshot())) {
			return false, false
		}
	}
	return true, false
}

// OpenRemovedBase opens any cut removed run in text item id that overlaps
// 1-based inclusive base lines [from, to] (e.g. an agent-order base: stop
// landing past row 10 of a cut removed run). Reports whether any run opened.
func (s *Source) OpenRemovedBase(id view.ItemID, snap *buffer.Snapshot, from, to int) bool {
	lv := s.Current().liveOf(id)
	if lv == nil || lv.Doc == nil {
		return false
	}
	t := s.tints[lv.Doc]
	if t == nil || t.noBase {
		return false
	}
	r := t.diffAt(snap)
	if r == nil {
		return false
	}
	opened := false
	for _, b := range r.blocks {
		if b.BaseLine < 0 || len(b.Lines) <= tintRemovedMax || t.open[b.BaseLine] {
			continue
		}
		lo, hi := b.BaseLine+1, b.BaseLine+len(b.Lines)
		if lo <= to && from <= hi {
			if t.open == nil {
				t.open = map[int]bool{}
			}
			t.open[b.BaseLine] = true
			opened = true
		}
	}
	return opened
}

// tintLoading is live excerpt lv's view.TextItem.Loading: its file's
// diff, whichever tint the source holds when it paints, not known for
// snap. A file with no tint (no base to diff) is never loading by it.
func (s *Source) tintLoading(lv *excerpt) func(*buffer.Snapshot, int, int) bool {
	return func(snap *buffer.Snapshot, _, _ int) bool {
		t := s.tints[lv.Doc]
		return t != nil && t.loading(snap)
	}
}

// tintBudgetOf is the source's budget of bytes diffed in a frame.
func (s *Source) tintBudgetOf() *tintBudget {
	if s.tintBud == nil {
		s.tintBud = &tintBudget{}
	}
	return s.tintBud
}

// SettleTints brings every shown file's diff to its buffer as it is now,
// before a frame paints: the names of the files whose diff became unknown
// or known again, or whose badge changed, since their items were made.
// Their items are made again (Patch's Names): "loading…" while unknown.
// UI goroutine.
func (s *Source) SettleTints() []string {
	bud := s.tintBudgetOf() // this frame's: every diff below and at paint
	bud.framed, bud.left = true, tintFrameMax
	var out []string
	for d, t := range s.tints {
		if t == nil {
			continue
		}
		unknown := t.loading(d.Buf.Snapshot())
		if (unknown != t.said || t.badge() != t.saidBadge) && t.file.path != "" {
			t.said, t.saidBadge = unknown, t.badge() // once a change: bind says it again as it makes the items
			out = append(out, t.file.path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// TintsBusy reports whether a file's diff is under way off the UI
// goroutine: its items may say "loading…" (Busy).
func (s *Source) TintsBusy() bool {
	for _, t := range s.tints {
		if t != nil && t.job != nil {
			return true
		}
	}
	return false
}

// tintFor makes the tint of file f, at path, for this build, once a build:
// the last one's if it reads the same base (it has followed the buffer
// since), else a new one. A file whose change is not of text has none:
// its excerpts are decorated by their focuses.
func (b *builder) tintFor(path string, f *mbuf.File, fc *changeset.FileChange) *fileTint {
	if f.Doc == nil || f.Now == nil {
		return nil
	}
	if fc == nil {
		fc = b.fileChange(path)
	}
	name, _ := b.s.mb.Name(path)
	t, created := b.s.makeTint(&b.tints, &b.tintsByFile, fileKey{path: name}, false, path, f.Doc, f.Now, fc, f.Disk, b.o.Base)
	if created {
		b.ticks += tickFile
	}
	return t
}

// tintable reports whether a file of change fc, its buffer at snap, has a
// tint: text, read as UTF-8 (makeTint makes none of any other; badgeOf
// lends none of an earlier build to one).
func tintable(fc *changeset.FileChange, snap *buffer.Snapshot) bool {
	return (fc == nil || fc.Content == changeset.Text) && snap.Format().Encoding == buffer.UTF8
}

// makeTint creates or reuses a fileTint for doc in tints (build or live).
func (s *Source) makeTint(tints *map[*view.Document]*fileTint, byFile *map[fileKey][]*view.Document, fk fileKey, owned bool, path string, doc *view.Document, snap *buffer.Snapshot, fc *changeset.FileChange, disk string, bt *BaseText) (*fileTint, bool) {
	// a ghost built first may have put its copy's tint of an earlier change
	// here (builder.ghost): the item of this change makes its own over it
	if t, ok := (*tints)[doc]; ok && (t == nil || !owned || !t.owned || sameCopyFC(t.fc, fc)) {
		return t, false
	}
	if !tintable(fc, snap) {
		putTint(tints, byFile, doc, nil)
		return nil, false
	}
	basePath := path
	if fc != nil {
		basePath = fc.OldPath
	}
	var held []byte
	switch {
	case fc == nil:
		held = []byte(disk) // no change: the file as saved is its base
	case basePath == "":
		held = []byte{} // added
	case fc.Old.Data != nil || fc.Old.Size == 0:
		held = fc.Old.Data
		if held == nil {
			held = []byte{}
		}
	}
	key := ""
	if bt != nil && bt.Read != nil && basePath != "" {
		key = bt.Key + "\x00" + basePath
	}
	if t := s.tints[doc]; t != nil && t.file == fk && t.owned == owned && t.key == key && (key != "" && (!owned || sameCopyFC(t.fc, fc)) || (t.fc == fc || owned && sameCopyFC(t.fc, fc)) && (fc != nil || t.disk == disk)) {
		putTint(tints, byFile, doc, t)
		return t, false
	}
	t := &fileTint{file: fk, owned: owned, fc: fc, key: key, budget: s.tintBudgetOf(), ctx: s.tintCtx(), wake: s.Wake, report: s.OnPanic}
	prior := s.priorTint(doc, fk, key, fc)
	switch {
	case held != nil:
		if fc == nil {
			t.disk = disk
		}
		t.setBase(held)
		if prior != nil && len(prior.open) > 0 && prior.baseIn && !prior.noBase &&
			prior.baseBOM == t.baseBOM && bytes.Equal(prior.base, t.base) && slices.Equal(prior.baseCRs, t.baseCRs) {
			t.open = maps.Clone(prior.open)
		}
	case prior != nil && prior.baseIn && !prior.noBase && prior.key == key && (key != "" || prior.fc == fc):
		t.baseIn, t.baseBOM, t.base, t.baseCRs = true, prior.baseBOM, prior.base, prior.baseCRs
		if len(prior.open) > 0 {
			t.open = maps.Clone(prior.open)
		}
	case key != "" && bt != nil:
		read := bt.Read
		t.read = func(ctx context.Context) ([]byte, error) { return read(ctx, basePath, TintBaseMax) }
	default:
		t.noBase = true
	}
	putTint(tints, byFile, doc, t)
	return t, true
}

// priorTint finds the previous tint for doc or the same file in O(1) across a
// cap-64 live<->copy transition so base bytes and opened cut runs carry.
func (s *Source) priorTint(doc *view.Document, fk fileKey, key string, fc *changeset.FileChange) *fileTint {
	if old := s.tints[doc]; old != nil {
		return old
	}
	if fk.path == "" {
		return nil
	}
	for _, d := range s.tintsByFile[fk] {
		if old := s.tints[d]; old != nil && old.baseIn && !old.noBase && (key == "" || old.key == key) {
			if key != "" || fc == nil || old.fc == fc || len(old.open) > 0 {
				return old
			}
		}
	}
	return nil
}

// badgeTint has the text file at path diffed though no item of it is bound
// (a change of line endings or of the byte order mark alone is a part with
// such a cause, causes, never shown live): its head says what the diff
// shows no line of (badgeOf), once the diff is known (SettleTints names the
// file when the badge changes).
func (b *builder) badgeTint(path string, causes map[partRef]string, fc *changeset.FileChange) bool {
	if fc == nil {
		fc = b.fileChange(path)
	}
	if fc == nil || fc.Content != changeset.Text {
		return false // never a binary file read for it
	}
	if causes != nil {
		if !slices.ContainsFunc(slices.Collect(maps.Values(causes)), func(c string) bool { return endsCause(c) || c == causeWords[reviewdoc.Hidden] }) {
			return false // no part of only an ending or a mark: nothing for a badge to say
		}
	} else if fc.OldPath == "" || fc.Old.Data == nil || fc.New.Data == nil ||
		(bytes.HasPrefix(fc.Old.Data, bom) == bytes.HasPrefix(fc.New.Data, bom) &&
			bytes.Contains(fc.Old.Data, []byte("\r\n")) == bytes.Contains(fc.New.Data, []byte("\r\n"))) {
		return false
	}
	canLive := true
	if b.patch {
		past, ok := b.s.mb.PatchCap(path, b.reload)
		if !ok && b.placeable(path) {
			b.placed(path) // its place checked by the reload's sameLive
		} else if !ok {
			b.refused = true // placed as a full build would, or built whole
		} else if past {
			b.placed(path) // placed past the cap, as a full build's b.file places it
		}
		canLive = ok && !past
	}
	if canLive {
		if f := b.file(path); f != nil {
			if f.Err == nil {
				if t := b.tintFor(path, f, fc); t != nil {
					t.loading(f.Now)
				}
				return false
			}
			var tm mbuf.ErrTooMany
			return errors.As(f.Err, &tm)
		}
		return false
	}
	return true
}

// tintCtx is the context of the tints' diffs: done when the source closes.
func (s *Source) tintCtx() context.Context {
	if s.tintStop == nil {
		s.tintBg, s.tintStop = context.WithCancel(context.Background())
	}
	return s.tintBg
}

// badgeOf is what the head of the file at path says its paint shows no
// line of (a change of line endings or of the byte order mark alone), as
// its tint last said it. A copy head shows no badge before paint and never
// takes an earlier live tint; no head takes a painted copy's tint of another
// change (a ghost's, say), nor an earlier build's tint of a file with none
// now (a live tint follows its buffer across changes: TestZZPO5LiveHeadSameBase...).
func (b *builder) badgeOf(path string, deleted bool, fc *changeset.FileChange, copyHead bool) string {
	fk := fileKey{path: path, deleted: deleted}
	if !deleted {
		n, err := b.s.mb.Name(path)
		if err != nil {
			return ""
		}
		fk.path = n
	}
	if fc == nil {
		fc = b.fileChangeKey(fileKey{path: path, deleted: deleted})
	}
	for _, owned := range [2]bool{false, true} {
		if !owned && copyHead {
			continue // a copy head never takes an earlier live tint
		}
		for _, pair := range [2]struct {
			tints  map[*view.Document]*fileTint
			byFile map[fileKey][]*view.Document
			prior  bool
		}{{b.tints, b.tintsByFile, false}, {b.s.tints, b.s.tintsByFile, true}} {
			for _, d := range pair.byFile[fk] {
				if t := pair.tints[d]; t != nil && t.owned == owned {
					if owned && !sameCopyFC(t.fc, fc) {
						continue // of an earlier change: a ghost puts its old tint in this build's table too
					}
					// the file's buffer now: the one this build read, else the
					// one open in a tab, else the tint's own
					now := d.Buf.Snapshot()
					if f := b.s.mb.Read(fk.path); !deleted && f != nil && f.Now != nil {
						now = f.Now
					} else if o := b.s.mb.Open(fk.path); !deleted && o != nil {
						now = o.Buf.Snapshot()
					}
					if pair.prior && !tintable(fc, now) {
						continue // an earlier build's tint of a file with none now (R81a)
					}
					if !b.patch { // a Patch may leave another head of the file as it was: SettleTints says it then
						t.saidBadge = t.badge()
					}
					return t.badge()
				}
			}
		}
	}
	return ""
}
