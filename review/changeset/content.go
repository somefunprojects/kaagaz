package changeset

import (
	"bytes"
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// typeOf groups modes by object type: the executable bit is not a type.
func typeOf(m Mode) Mode {
	if m == ModeExec {
		return ModeFile
	}
	return m
}

// contentOf says how the content of e is shown.
func contentOf(e Entry, huge int) Content {
	switch {
	case e.Mode == ModeSymlink:
		return Symlink
	case e.size() > int64(huge) || (e.Data == nil && e.size() > 0):
		return Huge
	case isBinary(e.Data):
		return Binary
	}
	return Text
}

// KindOf is the kind of content entry e holds, as the change set judges a
// side (contentOf): a symlink, content it does not hold (over HugeBytes),
// binary (isBinary), or text. An absent entry is text with no bytes.
func KindOf(e Entry) Content {
	switch {
	case e.Mode == ModeSymlink:
		return Symlink
	case e.Data == nil && e.size() > 0:
		return Huge
	case isBinary(e.Data):
		return Binary
	}
	return Text
}

// isBinary reports whether data is binary under git's rule: a NUL byte in the
// first 8000 raw bytes. Everything else (including invalid UTF-8 and control
// bytes) is text.
func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0
}

// IsBinary is the change set's own rule for whether bytes are text
// (isBinary): content it calls text is diffed and held as text.
func IsBinary(data []byte) bool { return isBinary(data) }

// Unheld reports which sides of c the change set does not hold: content
// over Options.HugeBytes, which it knows by its SHA-256 (OldOID, NewOID)
// alone. Only an add, a delete, a replace and an ignored file carry a side
// of content. A side that is not held is never shown and never reviewed:
// whoever reports what was examined says so (ruling R16), and nothing can
// mark it (review/ledger, review/reviewdoc).
func (c *Change) Unheld() (old, new bool) {
	switch c.Kind {
	case KindAdd, KindDelete, KindReplace, KindIgnored:
	default:
		return false, false
	}
	return len(c.Old) == 0 && c.OldOID != "" && c.OldOID != emptySum,
		len(c.New) == 0 && c.NewOID != "" && c.NewOID != emptySum
}

// emptySum is the SHA-256 of no bytes: an empty side is held whole.
const emptySum = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// opacity orders content kinds for Replace: the change takes the most opaque
// kind of its two sides.
var opacity = [...]int{Text: 0, Symlink: 1, Submodule: 2, Binary: 3, Huge: 4}

// fillChanges computes f.Changes and f.Content.
func fillChanges(ctx context.Context, f *FileChange, huge int, deadline time.Duration) error {
	if f.Status == Unreadable || f.Status == WorktreeOnly {
		return nil
	}
	oldKind, newKind := contentOf(f.Old, huge), contentOf(f.New, huge)
	f.Content = newKind
	var meta, content []Change
	switch f.Status {
	case Added, Copied:
		// A copy is shown as what it is to a reader: new content at a new
		// place. Its source is FileChange.OldPath, for presentation.
		if newKind == Text {
			meta = append(meta, Change{Kind: KindAdd, Path: f.NewPath, NewMode: f.New.Mode, Content: Text})
			hs, p, err := diffText(ctx, nil, f.New.Data, deadline)
			if err != nil {
				return err
			}
			f.Precision = p
			content = hunkChanges(f.NewPath, hs)
		} else {
			meta = append(meta, Change{Kind: KindAdd, Path: f.NewPath, NewMode: f.New.Mode, New: f.New.Data, Content: newKind, NewOID: f.New.sum().String()})
		}
		f.Changes = append(meta, content...)
		return nil
	case Deleted:
		f.Content = oldKind
		if oldKind == Text {
			meta = append(meta, Change{Kind: KindDelete, Path: f.OldPath, OldMode: f.Old.Mode, Content: Text})
			hs, p, err := diffText(ctx, f.Old.Data, nil, deadline)
			if err != nil {
				return err
			}
			f.Precision = p
			content = hunkChanges(f.OldPath, hs)
		} else {
			meta = append(meta, Change{Kind: KindDelete, Path: f.OldPath, OldMode: f.Old.Mode, Old: f.Old.Data, Content: oldKind, OldOID: f.Old.sum().String()})
		}
		f.Changes = append(meta, content...)
		return nil
	case Renamed:
		meta = append(meta, Change{Kind: KindRename, Path: f.NewPath, From: f.OldPath, Similarity: f.Similarity})
	}
	if f.Old.Mode != f.New.Mode {
		meta = append(meta, Change{Kind: KindMode, Path: f.NewPath, OldMode: f.Old.Mode, NewMode: f.New.Mode})
	}
	switch {
	case f.Old.sum() == f.New.sum():
	case oldKind == Text && newKind == Text:
		hs, p, err := diffText(ctx, f.Old.Data, f.New.Data, deadline)
		if err != nil {
			return err
		}
		f.Precision = p
		switch {
		case isBOMOnly(f.Old.Data, f.New.Data):
			content = []Change{{Kind: KindBOM, Path: f.NewPath, Hunks: hs}}
		case isEOLOnly(hs):
			content = []Change{{Kind: KindEOL, Path: f.NewPath, Hunks: hs}}
		default:
			content = hunkChanges(f.NewPath, hs)
		}
	default:
		k := newKind
		if opacity[oldKind] > opacity[k] {
			k = oldKind
		}
		content = []Change{{Kind: KindReplace, Path: f.NewPath, Old: f.Old.Data, New: f.New.Data, Content: k,
			OldOID: f.Old.sum().String(), NewOID: f.New.sum().String()}}
	}
	f.Changes = append(meta, content...)
	return nil
}

func hunkChanges(path string, hs []diffcore.Hunk) []Change {
	out := make([]Change, len(hs))
	for i := range hs {
		out[i] = Change{Kind: KindHunk, Path: path, Hunks: hs[i : i+1 : i+1]}
	}
	return out
}

// LFOnly is b with each CR LF as LF (a lone CR kept), and the offsets in
// the result of the LFs that had a CR: the review's tint and the gutter.
func LFOnly(b []byte) ([]byte, []int) {
	if bytes.IndexByte(b, '\r') < 0 {
		return b, nil
	}
	out := make([]byte, 0, len(b))
	var crs []int
	for i := 0; i < len(b); i++ {
		if b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n' {
			crs = append(crs, len(out))
			continue
		}
		out = append(out, b[i])
	}
	return out, crs
}

// CRLines is b (LFOnly's) with each CR as CR LF, and the offsets in the
// result of the LFs put in: in b a lone CR then an LF reads to bytetext as
// one CR LF; in the result each lone CR ends a line of its own, as it does
// elsewhere in b. The review's tint and the gutter.
func CRLines(b []byte) ([]byte, []int) {
	if bytes.IndexByte(b, '\r') < 0 {
		return b, nil
	}
	out := make([]byte, 0, len(b)+bytes.Count(b, []byte{'\r'}))
	var lfs []int
	for _, c := range b {
		out = append(out, c)
		if c == '\r' {
			lfs = append(lfs, len(out))
			out = append(out, '\n')
		}
	}
	return out, lfs
}

// DiffText diffs two text files as the review does (diffText, no
// deadline): what a file tab's change marks come from, so that they and the
// review agree on the same two texts.
func DiffText(ctx context.Context, old, new []byte) ([]diffcore.Hunk, error) {
	hs, _, err := diffText(ctx, old, new, 0)
	return hs, err
}

// diffText diffs two text files. Files over a megabyte get Myers alignment
// and no inner edits, which bounds the time of pathological inputs (A7).
func diffText(ctx context.Context, old, new []byte, deadline time.Duration) ([]diffcore.Hunk, diffcore.Precision, error) {
	o := diffcore.Options{Deadline: deadline}
	if len(old) > bigBytes || len(new) > bigBytes {
		o.Algorithm, o.InnerMaxBytes = diffcore.Myers, -1
	}
	r, err := diffcore.Diff(ctx, bytetext.New(old), bytetext.New(new), o)
	if err != nil {
		return nil, 0, err
	}
	if r.Fallback != nil {
		// Still a verified diff; the failure was a diffcore bug. Keep the
		// result, which Verify checks again.
		r.Precision = diffcore.Coarse
	}
	return r.Hunks, r.Precision, nil
}

// isBOMOnly reports whether a and b differ only by a leading UTF-8 byte order
// mark.
func isBOMOnly(a, b []byte) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	return len(b) == len(a)+3 && bytes.HasPrefix(b, []byte(bytetext.UTF8BOM)) && bytes.Equal(b[3:], a)
}

// isEOLOnly reports whether every hunk pairs lines that differ only in their
// terminators, each line ending in LF or CR LF: a conversion between the
// two. A final newline added or removed is an ordinary hunk, and so is a
// lone CR that comes or goes: it ends a line for some readers of a file and
// is a byte of the line for others (in Go it ends no comment and is dropped
// from a raw string), so it is content.
func isEOLOnly(hs []diffcore.Hunk) bool {
	if len(hs) == 0 {
		return false
	}
	for _, h := range hs {
		if h.Base.Len() != h.Target.Len() {
			return false
		}
		a, b := bytetext.New(h.Old), bytetext.New(h.New)
		if a.Lines() != b.Lines() {
			return false
		}
		for i := range a.Lines() {
			if ea, eb := a.EOL(i), b.EOL(i); ea != bytetext.LF && ea != bytetext.CRLF || eb != bytetext.LF && eb != bytetext.CRLF ||
				!bytes.Equal(bytetext.TrimEOL(a.Line(i)), bytetext.TrimEOL(b.Line(i))) {
				return false
			}
		}
	}
	return true
}

// parallel calls f(0) ... f(n-1) on GOMAXPROCS goroutines and returns the
// first error. It stops starting new calls once one fails or ctx is done.
func parallel(ctx context.Context, n int, f func(i int) error) error {
	var (
		mu    sync.Mutex
		next  int
		first error
		wg    safego.Group // a worker's panic is re-raised on the caller (R100)
	)
	work := func() {
		for {
			mu.Lock()
			if first == nil && ctx.Err() != nil {
				first = ctx.Err()
			}
			if first != nil || next >= n {
				mu.Unlock()
				return
			}
			i := next
			next++
			mu.Unlock()
			if err := f(i); err != nil {
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
				return
			}
		}
	}
	workers := min(runtime.GOMAXPROCS(0), n)
	for range workers {
		wg.Go("changeset: a parallel worker", work)
	}
	wg.Wait()
	return first
}
