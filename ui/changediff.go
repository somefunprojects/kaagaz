package ui

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// A file tab's change marks come from its own diff: the review's base file
// against the buffer's text, by the review's diff (changeset.DiffText), off
// the UI goroutine, whether or not a review was ever loaded. One diff per
// document: a second view of the file is a view of the same tab.

// chgLiveMax is the largest text (bytes) diffed again after each edit; a
// larger one is diffed again only when its buffer is as saved (an open, a
// save, a merge into an unchanged file) and when the base is looked at.
// Measured (ui/DECISIONS.md, "Change marks"): 512 KiB diffs in about 9 ms,
// 768 KiB in 18 ms.
const chgLiveMax = 512 << 10

// chgBaseMax is the largest base file read.
const chgBaseMax = 32 << 20

// chgRange is a changed place of a tab's text: lines [from, to) added or
// changed, or, empty, lines removed just before from.
type chgRange struct{ from, to int }

// chgState is a tab's change marks: the ranges of its last diff, at the
// revision rev of its text, moved forward through the edits since as they
// are painted (at); and the one job that makes them. UI goroutine, but res,
// which the job sets under w.mu.
type chgState struct {
	rev       buffer.Rev
	spans     []chgRange
	baseLines [][2]int               // parallel to spans: 0-based [start, end) base lines per hunk (shared with blame.go)
	gitLines  [][2]int               // parallel to spans: chgDiffBytes' gitLines, blame's (blame.go)
	base      []byte                 // the base's text, line ends as LF; nil: none (yet)
	baseText  *bytetext.Text         // lazy line index of base; cleared when base changes or is dropped
	remCache  map[baseRange][]string // lazy extracted base lines; cleared when base changes or is dropped
	key       string                 // what the base was read as (a blob id, a sum)
	noBase    bool                   // the base holds no text file here: no marks

	landed  uint64     // diffs landed: the scrollbar's ticks of them are worked out again (laneKeyOf)
	diffed  buffer.Rev // the revision the last job diffed
	looked  uint64     // w.chgLook when the base was last read
	reloads uint64     // saves or disk merges (relook): blame checks this beside chgLook
	running bool
	cancel  context.CancelFunc
	res     *chgResult
}

type chgResult struct {
	rev       buffer.Rev
	spans     []chgRange
	baseLines [][2]int
	gitLines  [][2]int
	ok        bool // spans are a diff's
	looked    bool // the base was read: base, key and noBase are its
	base      []byte
	key       string
	noBase    bool
}

// chgOn reports whether file tabs have a base to diff against: the
// review's (a commit of the repository), on this machine. A host's
// loader (ReviewLoad) gives none.
func (w *Workspace) chgOn() bool {
	return w.rv.off == "" && w.cfg.ReviewLoad == nil && !w.cfg.Remote && (w.cfg.Base != "" || w.cfg.AutoBase || w.rv.baseOverride != "")
}

// readBase reads the base's file name. Off the UI goroutine. A base
// from the repository is git's (R117 B), through the workspace's one git
// cat-file (blameLister, R104's guards), as the paint reads it
// (paintBaseOf): the blob git names at name in base (resolved now, so a
// moved HEAD is seen), and key its id. A blob id not seen before (known)
// is looked up with git ls-tree: a path whose entry is not a regular
// file (a symlink, a submodule, a folder) is not in the base. The blob
// known, whose bytes the caller has (have), is not read again: data is
// nil. Where git gives no answer (missing, older than 2.36, not running,
// no answer within gitguard.Stall), the object reader reads it, the load's
// fallback (changeset.Options.BaseBlobs).
func (w *Workspace) readBase(ctx context.Context, name, base, sessionHead string, autoBase bool, known string, have bool) ([]byte, string, error) {
	if base == "" && autoBase {
		db, err := gitlist.ResolveBase(ctx, w.cfg.Root, gitlist.ResolveBaseRequest{SessionHead: sessionHead}, gitlist.Options{})
		if err != nil {
			return nil, "", err
		}
		base = db.ID
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return nil, "", changeset.ErrNotInBase
		}
	}
	data, key, err := w.readBaseGit(ctx, name, base, known, have)
	if err == nil || errors.Is(err, changeset.ErrNotInBase) || errors.Is(err, errFiltered) || gitlist.KindOf(err) == gitlist.TooBig || ctx.Err() != nil {
		return data, key, err // git's answer
	}
	return changeset.BaseFile(ctx, w.cfg.Root, base, name, chgBaseMax)
}

// readBaseGit is readBase's read through git, within gitguard.Stall.
func (w *Workspace) readBaseGit(ctx context.Context, name, base, known string, have bool) ([]byte, string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitguard.Stall)
	defer cancel()
	l, err := w.blameLister(ctx)
	if err != nil {
		return nil, "", err
	}
	full := l.Prefix() + name
	oid, _, err := l.BlobInfo(ctx, base+":"+full)
	switch {
	case gitlist.KindOf(err) == gitlist.Missing:
		return nil, "", changeset.ErrNotInBase
	case err != nil:
		return nil, "", err
	case oid == known && have:
		return nil, oid, nil
	case oid != known:
		mode, typ, id, err := l.TreeEntry(ctx, base, full)
		switch {
		case gitlist.KindOf(err) == gitlist.Missing:
			return nil, "", changeset.ErrNotInBase
		case err != nil:
			return nil, "", err
		case typ != "blob" || mode != "100644" && mode != "100755":
			return nil, "", changeset.ErrNotInBase
		}
		oid = id // the base resolved now (a ref moved between the two asks)
	}
	data, err := l.Blob(ctx, oid, chgBaseMax)
	if err != nil {
		return nil, "", err
	}
	// git's cleaned side (R117 B), with no filter run here (R104: a tab
	// says nothing of filters): a file git converts by its line ends only,
	// CRLF on disk where the blob has LF, is compared with the blob as
	// checked out (CRLF), so only its edits paint; one a filter driver,
	// ident or an encoding converts has no marks (KNOWN-LIMITS): its
	// cleaned bytes are the filter's alone
	if disk, derr := gitobj.ReadRegular(nil, filepath.Join(w.cfg.Root, filepath.FromSlash(name)), chgBaseMax, false); derr == nil && !bytes.Equal(disk, data) {
		converts, lineEnds, cerr := l.Conversion(ctx, full)
		crlf := []byte("\r\n")
		switch {
		case cerr != nil || converts && !lineEnds:
			return nil, "", errFiltered
		case lineEnds && bytes.Contains(disk, crlf) && !bytes.Contains(data, crlf):
			return bytes.ReplaceAll(data, []byte("\n"), crlf), oid + " as checked out", nil
		}
	}
	return data, oid, nil
}

// errFiltered: git runs a filter on the file on its way in; its tab has
// no change marks.
var errFiltered = errors.New("git filters this file: no change marks")

// pollChanges takes t's landed diff and starts the next when one is due.
// It reports whether the marks changed. UI goroutine (poll).
func (w *Workspace) pollChanges(t *tab) bool {
	c := &t.chg
	changed := false
	w.mu.Lock()
	res := c.res
	c.res = nil
	w.mu.Unlock()
	if res != nil {
		oldKey := c.key
		c.running, c.cancel = false, nil
		if res.looked {
			if res.key != c.key || !sameByteSlice(res.base, c.base) || res.noBase != c.noBase {
				c.baseText, c.remCache = nil, nil
			}
			c.base, c.key, c.noBase = res.base, res.key, res.noBase
		}
		c.landed++
		c.rev, c.spans, c.baseLines, c.gitLines = res.rev, nil, nil, nil
		if res.ok {
			c.spans, c.baseLines, c.gitLines = res.spans, res.baseLines, res.gitLines
		}
		if len(c.base) > chgLiveMax && !w.anyRemovedOpen(t) {
			c.dropBase() // a big file's base is read again when its next diff is due (chgDue): 20 tabs do not hold 640 MiB
		}
		w.reconcileRemovedOpen(t, oldKey, res.ok)
		changed = true
	}
	if !c.running && c.base != nil && (!w.chgShown(t) || len(c.base) > chgLiveMax && !w.anyRemovedOpen(t)) {
		c.dropBase() // a tab not shown (or big file with no open block) keeps its marks, not its base's text
	}
	snap := t.doc.Buf.Snapshot()
	look, due := w.chgDue(t, snap)
	if !due {
		return changed
	}
	c.running, c.diffed, c.looked = true, snap.Rev(), w.chgLook
	ctx, cancel := context.WithCancel(w.life)
	c.cancel = cancel
	base, key, name := c.base, c.key, t.path
	baseRev, sessionHead, autoBase := w.activeBase(), w.rv.sessionHead, w.cfg.AutoBase && w.rv.baseOverride == ""
	w.spawnLayer("changes", "file change marks", func() {
		defer cancel()
		r := &chgResult{rev: snap.Rev()} // one that panicked: no marks
		defer func() {
			w.mu.Lock()
			c.res = r
			w.mu.Unlock()
			w.wakeUp()
		}()
		if look {
			data, k, err := w.readBase(ctx, name, baseRev, sessionHead, autoBase, key, base != nil)
			switch {
			case errors.Is(err, changeset.ErrNotInBase):
				r.looked, r.noBase, base = true, true, nil
			case err != nil:
				// unreadable now (a ref moved to a commit whose blob is
				// missing, a shallow clone): no marks rather than stale
				// ones, till the next look
				r.looked, base = true, nil
			case k != key || base == nil:
				r.looked, r.key = true, k
				r.base, r.noBase = chgText(data)
				base = r.base
			default:
				r.looked, r.base, r.key = true, base, key
			}
		}
		if base == nil {
			return
		}
		r.spans, r.baseLines, r.gitLines, r.ok = chgDiffGit(ctx, base, snap)
	})
	return changed
}

// chgDue reports whether t's next diff is due now (and whether it reads
// the base first): what pollChanges starts, and what Busy waits on.
func (w *Workspace) chgDue(t *tab, snap *buffer.Snapshot) (look, due bool) {
	c := &t.chg
	if c.running || !w.chgOn() || !w.chgShown(t) || w.isLib(t.path) { // an outside file has no base: no marks
		return false, false // a tab behind another is diffed when shown: a session's fifty tabs do not read fifty bases at once
	}
	look = c.looked != w.chgLook
	dropped := c.base == nil && c.key != "" // its text let go (pollChanges): read again with the next diff
	if !look && c.base == nil && !dropped {
		return false, false // no base here, or it could not be read
	}
	if dropped && w.anyRemovedOpen(t) {
		return true, true // an open removed block needs its base text read again off the UI goroutine
	}
	if !look && (snap.Rev() == c.diffed || snap.Text().Len() > chgLiveMax && t.doc.Modified()) {
		return false, false
	}
	return look || dropped, true
}

// MarksSettling reports whether a file tab's change marks are being made
// or are due: a frame painted now may not show them yet. For tests that
// compare whole frames (testrig frame-is), as LanesSettling.
func (w *Workspace) MarksSettling() bool {
	for _, t := range w.tabs {
		if _, due := w.chgDue(t, t.doc.Buf.Snapshot()); due || t.chg.running {
			return true
		}
	}
	return false
}

// chgText is the base's bytes as text to diff: line ends as LF and no
// byte order mark; none (no marks) if the change set's rule calls them
// binary (a NUL in the first 8000 raw bytes, checked before trimming the BOM).
func chgText(data []byte) ([]byte, bool) {
	if changeset.IsBinary(data) {
		return nil, true
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	return lfOnly(data), false
}

// lfOnly is changeset.LFOnly's bytes.
func lfOnly(b []byte) []byte {
	lf, _ := changeset.LFOnly(b)
	return lf
}

// chgDiffSnap diffs base against a buffer snapshot, judging binary-ness on the
// file's raw bytes (before any UTF-8 BOM is stripped) and diffing the encoded
// raw bytes for both editable (UTF-8, UTF-16) and read-only buffers so base and
// now compare like with like.
func chgDiffSnap(ctx context.Context, base []byte, snap *buffer.Snapshot) ([]chgRange, [][2]int, bool) {
	spans, baseLines, _, ok := chgDiffGit(ctx, base, snap)
	return spans, baseLines, ok
}

// chgDiffGit is chgDiffSnap and chgDiffBytes' gitLines (blame's).
func chgDiffGit(ctx context.Context, base []byte, snap *buffer.Snapshot) ([]chgRange, [][2]int, [][2]int, bool) {
	if isBinarySnap(snap) {
		return nil, nil, nil, false
	}
	var buf bytes.Buffer
	if err := snap.Encode(&buf); err != nil {
		return nil, nil, nil, false
	}
	now := lfOnly(bytes.TrimPrefix(buf.Bytes(), []byte("\xef\xbb\xbf")))
	return chgDiffBytes(ctx, base, now, snap.Text(), snap.Format().Encoding == buffer.UTF8)
}

// chgDiffLines diffs base against text, also returning each hunk's 0-based
// [start, end) base line range. Kept only for untouched ui/zz_b4_marks_test.go.
func chgDiffLines(ctx context.Context, base []byte, text rope.Rope) ([]chgRange, [][2]int, bool) {
	now := []byte(text.String())
	if changeset.IsBinary(now) {
		return nil, nil, false // the review's rule: a binary file has no lines to mark
	}
	spans, baseLines, _, ok := chgDiffBytes(ctx, base, lfOnly(now), text, true)
	return spans, baseLines, ok
}

// chgDiffBytes diffs base and nowLF (LFOnly's) in the review's line
// model (bytetext): an LF ends a line, and so does a lone CR, also one
// right before a CR LF ("\r\r\n" is two lines, changeset.CRLines, as
// reviewcomp's tint). A hunk's target lines are mapped to text (text/rope,
// where only an LF ends a line) by the lone CRs of text: a hunk can start
// or end part way along a line of text. gitLines is baseLines as blame
// gives them to mapBufLineToBase, made here once: each end as git counts
// the base's lines (an LF alone ends one) less text's lone CRs before the
// hunk's end, and a start of -1, or -2 where the line the hunk ends at
// changed (it ends after a lone CR in the base, or, removing lines, in
// text). Bytes
// not UTF-8 (crs false: UTF-16's CRs are not text's) are diffed and mapped
// by line as before.
func chgDiffBytes(ctx context.Context, base, nowLF []byte, text rope.Rope, crs bool) ([]chgRange, [][2]int, [][2]int, bool) {
	var bCR, nCR []int // the LFs put in, one after each CR
	if !utf16BOM(base) {
		base, bCR = changeset.CRLines(base)
	}
	if crs {
		nowLF, nCR = changeset.CRLines(nowLF)
	}
	hs, err := changeset.DiffText(ctx, base, nowLF)
	if err != nil {
		return nil, nil, nil, false
	}
	out := make([]chgRange, 0, len(hs))
	baseLines := make([][2]int, 0, len(hs))
	gitLines := make([][2]int, 0, len(hs))
	var lone []int
	if nCR != nil {
		lone = loneCRs(text)
	}
	lines := text.LineCount()
	at := func(k int) int { // the start of line k: after k ends, each an LF or a lone CR
		j := sort.Search(len(lone), func(j int) bool { return j+text.OffsetToPoint(lone[j]).Line+1 > k })
		if j > 0 && j+text.OffsetToPoint(lone[j-1]).Line == k {
			return lone[j-1] + 1
		}
		if k-j >= lines {
			return text.Len()
		}
		return text.LineStart(k - j)
	}
	for _, h := range hs {
		out = append(out, chgRange{at(h.Target.Start), at(h.Target.End)})
		baseLines = append(baseLines, [2]int{h.Base.Start, h.Base.End})
		bEnd, tEnd := h.BaseOff+len(h.Old), h.TargetOff+len(h.New)
		g := [2]int{-1, h.Base.End - sort.SearchInts(bCR, bEnd)}
		_, cut := slices.BinarySearch(bCR, bEnd-1) // the base's side ends after a lone CR
		_, mid := slices.BinarySearch(nCR, tEnd-1) // text's too: part way along a line of text
		if mid && len(h.New) > 0 {
			g[1]++ // that line is counted once, as mapBufLineToBase counts it
		} else if cut || mid {
			g[0] = -2
		}
		gitLines = append(gitLines, g)
	}
	return out, baseLines, gitLines, true
}

// utf16BOM reports whether b starts with a UTF-16 byte order mark: its CRs
// are not a text's (buffer.Open reads it as UTF-16).
func utf16BOM(b []byte) bool {
	return bytes.HasPrefix(b, []byte{0xFF, 0xFE}) || bytes.HasPrefix(b, []byte{0xFE, 0xFF})
}

// loneCRs is the offsets of text's lone CRs (a CR no LF follows), read in
// place: each ends a line of the diff's (chgDiffBytes) and none of text's.
func loneCRs(text rope.Rope) []int {
	var at []int
	pos := 0
	for c := range text.Chunks(0, text.Len()) { // a chunk never ends between "\r" and "\n"
		for i := 0; ; i++ {
			k := strings.IndexByte(c[i:], '\r')
			if k < 0 {
				break
			}
			if i += k; i+1 == len(c) || c[i+1] != '\n' {
				at = append(at, pos+i)
			}
		}
		pos += len(c)
	}
	return at
}

// loneSeen is loneCRs of the last few texts (each one revision of one
// buffer) mapBufLineToBase was given the diff's own base lines for; blame
// gives it gitLines, which need none.
var loneSeen struct {
	sync.Mutex
	m map[rope.Rope][]int
}

// mapBufLineToBase maps 0-based buffer line bufLine to its 0-based base line
// using the sorted whole-file diff hunks spans and parallel baseLines (in
// text's coordinates; chgDiffBytes' gitLines when lone CRs come or go). changed is true
// when bufLine lies inside an added or modified hunk, has lines removed part
// way along it (after a lone CR), or starts where a hunk whose base side
// ends part way along a line (gitLines: a start of -2) ends. Line model: the diff's
// (chgDiffBytes) mapped back to text's.
func mapBufLineToBase(text rope.Rope, spans []chgRange, baseLines [][2]int, bufLine int) (baseLine int, changed bool) {
	var lone []int // base lines that are the diff's (not gitLines'): text's lone CRs count
	if len(spans) > 0 && len(baseLines) > 0 && baseLines[0][0] >= 0 {
		loneSeen.Lock()
		var ok bool
		if lone, ok = loneSeen.m[text]; !ok {
			if len(loneSeen.m) >= 4 || loneSeen.m == nil {
				loneSeen.m = map[rope.Rope][]int{}
			}
			lone = loneCRs(text)
			loneSeen.m[text] = lone
		}
		loneSeen.Unlock()
	}
	idx := func(off int, ceil bool) int { // off's line in the diff's model
		p := text.OffsetToPoint(off)
		n := sort.SearchInts(lone, off)
		afterCR := n > 0 && lone[n-1] == off-1
		if ceil && p.Col > 0 && !afterCR {
			n++ // the end of a last line with no newline
		}
		return p.Line + n
	}
	delta := 0
	for i, r := range spans {
		if i >= len(baseLines) {
			break
		}
		baseEnd := baseLines[i][1]
		tStart := text.OffsetToPoint(r.from).Line
		if bufLine < tStart {
			return bufLine + delta, false
		}
		if r.to > r.from {
			pEnd := text.OffsetToPoint(r.to)
			tEnd := pEnd.Line
			if pEnd.Col > 0 {
				tEnd++
			}
			if bufLine < tEnd || bufLine == tEnd && pEnd.Col == 0 && baseLines[i][0] == -2 {
				return -1, true
			}
			delta = baseEnd - idx(r.to, true)
		} else {
			n := sort.SearchInts(lone, r.from)
			if bufLine == tStart && (n > 0 && lone[n-1] == r.from-1 || baseLines[i][0] == -2) {
				return -1, true
			}
			delta = baseEnd - idx(r.from, false)
		}
	}
	return bufLine + delta, false
}

// at gives t's change ranges in snap: the diff's, moved through the edits
// since its revision. The ranges are kept moved to the newest revision
// asked for, so a frame resolves only the edits since the last frame.
func (c *chgState) at(snap *buffer.Snapshot) []chgRange {
	if len(c.spans) == 0 || snap.Rev() < c.rev {
		return nil
	}
	if snap.Rev() == c.rev {
		return c.spans
	}
	out := make([]chgRange, 0, len(c.spans))
	var outBase [][2]int
	var outGit [][2]int
	if len(c.baseLines) == len(c.spans) {
		outBase = make([][2]int, 0, len(c.baseLines))
	}
	for i, r := range c.spans {
		bias := rope.Right // a changed range does not take in text typed before it
		if r.to == r.from {
			bias = rope.Left // a dot stays at its line's start when text is typed there
		}
		a, err := snap.Resolve(buffer.Stamped{Rev: c.rev, Off: r.from, Bias: bias})
		if err != nil {
			return nil
		}
		b := a
		if r.to > r.from {
			if b, err = snap.Resolve(buffer.Stamped{Rev: c.rev, Off: r.to, Bias: rope.Left}); err != nil {
				return nil
			}
			if b <= a {
				continue // every line of it deleted since: the next diff says what is there
			}
		}
		out = append(out, chgRange{a, b})
		if outBase != nil {
			outBase = append(outBase, c.baseLines[i])
		}
		if len(c.gitLines) == len(c.spans) {
			outGit = append(outGit, c.gitLines[i])
		}
	}
	c.rev, c.spans, c.baseLines, c.gitLines = snap.Rev(), out, outBase, outGit
	return out
}

// sideShows reports whether a side shows t now.
func (w *Workspace) sideShows(t *tab) bool {
	for p := range w.sides {
		if v := w.sides[p].cur; v != nil && v.kind == kindFile && v.file == t {
			return true
		}
	}
	return false
}

// chgShown reports whether t's change marks are on screen: a side shows
// t, or shows a tour with an excerpt of t's document (mbComments), laid
// out as reviewShown says (LayoutFile: only the side with the keys).
func (w *Workspace) chgShown(t *tab) bool {
	if w.sideShows(t) {
		return true
	}
	for p := range w.sides {
		laid := w.cfg.Layout != LayoutFile || !w.twoSides() || paneID(p) == w.kside
		if v := w.sides[p].cur; laid && v != nil && v.kind == kindResults && v.res != nil && v.res.by == byTour && v.res.m.Shows(t.doc) {
			return true
		}
	}
	return false
}

// chgLanded counts every file's diffs landed (a tour's LaneKey).
func (w *Workspace) chgLanded() uint64 {
	var n uint64
	for _, t := range w.tabs {
		n += t.chg.landed
	}
	return n
}

// relook has t read its base again with its next diff (a save, a merge).
func (c *chgState) relook(w *Workspace) {
	c.looked = w.chgLook - 1
	c.reloads++
}

// dropBase releases the cached base text and derived line slices.
func (c *chgState) dropBase() {
	c.base = nil
	c.baseText = nil
	c.remCache = nil
}

// sameByteSlice reports whether a and b share the exact same backing array and
// length, in O(1).
func sameByteSlice(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return (a == nil) == (b == nil)
	}
	return &a[0] == &b[0]
}

// baseLineStrings returns the base file's 0-based lines [r.start, r.end)
// without line terminators, cached per baseRange while c.base is held so
// view.RowBlock reuses its blockIndex across frames. Line model: chgDiffBytes'
// (changeset.CRLines: a lone CR ends a line, also before a CR LF).
func (c *chgState) baseLineStrings(r baseRange) []string {
	if c.base == nil || r.end <= r.start || r.start < 0 {
		return nil
	}
	if lines, ok := c.remCache[r]; ok {
		return lines
	}
	if c.baseText == nil {
		b := c.base
		if !utf16BOM(b) {
			b, _ = changeset.CRLines(b) // as chgDiffBytes splits it
		}
		c.baseText = bytetext.New(b)
	}
	n := c.baseText.Lines()
	if r.start >= n {
		return nil
	}
	end := min(r.end, n)
	lines := make([]string, 0, end-r.start)
	for i := r.start; i < end; i++ {
		ln := c.baseText.Line(i)
		ln = bytes.TrimSuffix(ln, []byte{'\n'})
		ln = bytes.TrimSuffix(ln, []byte{'\r'})
		lines = append(lines, string(ln))
	}
	if c.remCache == nil {
		c.remCache = map[baseRange][]string{}
	}
	c.remCache[r] = lines
	return lines
}

// dropChanges ends t's job (its tab is closing); what lands later is
// nobody's.
func (t *tab) dropChanges() {
	if t.chg.cancel != nil {
		t.chg.cancel()
	}
}
