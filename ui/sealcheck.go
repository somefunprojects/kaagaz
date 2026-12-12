package ui

import (
	"bytes"
	"context"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// R84: a comment's place is checked against the bytes read when it is sealed.
// It only reads: the save is the send's, the merge the poll's (RISK row 2).
const readWait = 5 * time.Second

type fileRead struct {
	doc *view.Document // the path's when the send began; nil: not open
	rev buffer.Rev     // its, when its text was the bytes read
	why string         // not vouched for: the reason, and what the person can do
}

// diskText is path's text as read now, or why there is none.
func (w *Workspace) diskText(ctx context.Context, path string) (text, why string) {
	return w.diskTextOf(ctx, path, nil)
}

// diskTextOf is diskText for doc's file. A text read from bytes that are
// not text (U+FFFD for the bad ones) is no text unless doc's own text was
// read so too (a tab opened on such a file).
func (w *Workspace) diskTextOf(ctx context.Context, path string, doc *view.Document) (text, why string) {
	data, id, err := w.cfg.Store.Read(ctx, w.storePath(path))
	if err == nil && !id.Exists {
		return "", "file deleted or renamed — delete draft or restore file"
	}
	if err == nil {
		var b *buffer.Buffer
		if b, err = buffer.Open(bytes.NewReader(data), buffer.Options{}); err == nil && b.Snapshot().BadBytes() && (doc == nil || !doc.Buf.Snapshot().BadBytes()) {
			return "", "file not text — restore file, resend" // its text is a lossy reading of the bytes
		}
		if err == nil {
			return b.Snapshot().Text().String(), ""
		}
	}
	return "", "file unreadable — fix permissions, resend"
}

// check compares the document with the bytes read now.
func (w *Workspace) check(ctx context.Context, path string, r fileRead) fileRead {
	text, why := w.diskTextOf(ctx, path, r.doc)
	switch {
	case why != "":
		r.why = why
	case r.doc == nil:
		r.why = "file not open — open it and resend"
	default:
		s := r.doc.Buf.Snapshot()
		r.rev = s.Rev()
		if s.Text().String() != text {
			r.why = "file changed on disk — resend"
			if r.doc.DiskConflict() {
				r.why = "disk conflict — resolve, resend"
			} else if r.doc.Modified() {
				r.why = "unsaved changes — save and resend"
			}
		}
	}
	return r
}
