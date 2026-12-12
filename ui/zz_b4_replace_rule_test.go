package ui

import (
	"bytes"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// b4: project-wide replace skips a file and names the reason "binary" by
// its own rule (a NUL anywhere, or not valid UTF-8). A valid UTF-8 file with
// a NUL past byte 8000 opens editable and is text to the change set and the
// review (git's rule), yet replace skips it as "binary".
func TestZZB4ReplaceLateNulIsNotBinary(t *testing.T) {
	data := bytes.Repeat([]byte("hello world\n"), 700) // 8400 bytes
	data[8100] = 0
	if changeset.IsBinary(data) {
		t.Fatal("premise: text under git's rule")
	}
	if isBinaryOrInvalidUTF8(data) {
		t.Errorf("replace across files skips a late-NUL UTF-8 file with reason \"binary\"; the review calls it text")
	}
}
