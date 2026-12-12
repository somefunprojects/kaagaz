package reviewdoc

import "github.com/somefunprojects/kaagaz/review/claim"

// BaseFile returns the base version of the item's file: its base path and
// its bytes, which the item's removed lines are part of (Part.BaseOff). ok
// is false when there is no base side (an added file), when it is not a
// regular file, or when its bytes are not held (content too large).
// Callers must not modify text.
func (it *Item) BaseFile() (path string, text []byte, ok bool) {
	f := it.file
	if f == nil || f.OldPath == "" || !f.Old.Mode.IsRegular() {
		return "", nil, false
	}
	if f.Old.Data == nil && f.Old.Size > 0 {
		return "", nil, false
	}
	return f.OldPath, f.Old.Data, true
}

// BaseRegular reports whether the item's file has a base side that is a
// regular file: BaseFile's other refusal is its bytes not held (too large).
func (it *Item) BaseRegular() bool {
	f := it.file
	return f != nil && f.OldPath != "" && f.Old.Mode.IsRegular()
}

// NewFile is BaseFile's other side: the item's file as the review read it
// (the change's new side), which its parts' TargetLine count lines of. ok
// is false when there is no new side (a deleted file), when it is not a
// regular file, or when its bytes are not held. Callers must not modify
// text.
func (it *Item) NewFile() (path string, text []byte, ok bool) {
	f := it.file
	if f == nil || f.NewPath == "" || !f.New.Mode.IsRegular() {
		return "", nil, false
	}
	if f.New.Data == nil && f.New.Size > 0 {
		return "", nil, false
	}
	return f.NewPath, f.New.Data, true
}

// BaseLabel names the document's base as review/claim words it
// (claim.BaseName): what a comment on removed lines gives as its label
// (comments.BaseSelection.Label), with Doc.Scope as its id. It is not
// escaped for display (a ref name comes from the repository): the caller
// escapes it as it does any value. "" when the document has no change set.
func (d *Doc) BaseLabel() string {
	if d.Ledger == nil || d.Ledger.ChangeSet == nil {
		return ""
	}
	return claim.BaseName(claim.Of(d.Ledger.ChangeSet), func(s string) string { return s })
}
