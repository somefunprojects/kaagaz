package buffer

import (
	"bytes"
	"errors"
	"testing"
)

// BIG (text/buffer/buffer.go:668): Fix() returns early when cur.readOnly != roNone
// instead of cur.readOnly == roFixed. On a buffer opened with undecodable bytes
// (roBytes), Fix() is a no-op: Snapshot.Fixed() stays false, ReloadReadOnly with
// valid UTF-8 then sees cur.readOnly == roBytes and turns readOnly off (roNone),
// and Apply lands an edit in a buffer that Fix() was called on.
func TestZZDC2RevFixOnBadBytesBufferUnfixedByReload(t *testing.T) {
	b, err := Open(bytes.NewReader([]byte("bad \xff\n")), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !b.Snapshot().ReadOnly() || b.Snapshot().Fixed() {
		t.Fatalf("premise: want roBytes (readOnly=true, fixed=false), got readOnly=%v fixed=%v",
			b.Snapshot().ReadOnly(), b.Snapshot().Fixed())
	}

	b.Fix()
	if !b.Snapshot().Fixed() {
		t.Errorf("after Fix() on roBytes buffer: Fixed()=false, want true")
	}
	var rawAfterFix bytes.Buffer
	if err := b.Snapshot().Encode(&rawAfterFix); err != nil || rawAfterFix.String() != "bad \xff\n" {
		t.Errorf("Encode after Fix() on roBytes buffer = (%q, %v), want (%q, nil)", rawAfterFix.String(), err, "bad \xff\n")
	}

	valid, err := Open(bytes.NewReader([]byte("good\n")), Options{})
	if err != nil {
		t.Fatal(err)
	}
	rev, err := b.ReloadReadOnly(valid.Snapshot())
	if err != nil {
		t.Fatalf("ReloadReadOnly: %v", err)
	}
	snap := b.Snapshot()
	if !snap.Fixed() || !snap.ReadOnly() {
		t.Errorf("after ReloadReadOnly(valid) on Fixed roBytes buffer: fixed=%v readOnly=%v, want true/true",
			snap.Fixed(), snap.ReadOnly())
	}

	res, err := b.Apply(Tx{
		Actor:   1,
		Base:    rev,
		Changes: mustSet(t, snap.Text().Len(), rp(0, 0, "EDITED ")),
	})
	after := b.Snapshot()
	if !errors.Is(err, ErrReadOnly) || after.Text().String() != "good\n" || !after.Fixed() {
		t.Fatalf("edit landed in a Fix()ed buffer after ReloadReadOnly: err=%v (want ErrReadOnly), res.Rev=%d, rev=%d, fixed=%v, text=%q (want %q)",
			err, res.Rev, after.Rev(), after.Fixed(), after.Text().String(), "good\n")
	}
}
