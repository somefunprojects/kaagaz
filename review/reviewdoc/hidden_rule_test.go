package reviewdoc

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/readback"
)

// Bytes that are not text are shown as a hex dump, every one of them: the
// checker reads the dump back to the bytes, a column maps to its byte, and
// a receipt of the dump's lines marks the item (it was shown in full).
func TestBinaryIsShownAsHexAndMarkable(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2, 0xff, 0xfe, 7}, 40)...)
	base := tree{"logo.png": append(slices.Clone(png), 1)}
	target := tree{"logo.png": append(slices.Clone(png), 2, 3)}
	s, err := Open(NewMemStore(), build(t, synth(t, "base1", base, target)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	d := s.Doc()
	if !d.Complete() {
		t.Fatal(d.Covered())
	}
	img := find(t, d, "logo.png", "")
	var got []byte
	for _, l := range img.Lines() {
		if l.Kind == LineDigest {
			t.Fatalf("a digest line: %s", l.Text)
		}
		if l.Kind != LineNew {
			continue
		}
		if !l.Hex || l.Exact {
			t.Fatalf("not a hex line: %+v", l)
		}
		b, ok := readback.HexLine(l.Text[1:], l.Off)
		if !ok || l.Text[1:] != display.HexLine(l.Off, b) {
			t.Fatalf("a hex line does not read back: %q", l.Text)
		}
		got = append(got, b...)
	}
	if !bytes.Equal(got, target["logo.png"]) {
		t.Fatalf("the hex dump holds %d bytes, not the file's %d", len(got), len(target["logo.png"]))
	}
	if err := s.Mark(img.Content); err != nil { // R115: a tick, no receipt
		t.Fatalf("the hex dump's item was not marked: %v", err)
	}
	if it, _ := s.Doc().Item(img.Content); it.State != Reviewed {
		t.Fatal("not marked from its hex dump")
	}
}

// Content the change set does not hold is named by its SHA-256 and can
// never be marked: no receipt, and Check holds the document to both.
func TestContentNotHeldIsNamedAndNeverMarked(t *testing.T) {
	const sum = "5f70bf18a086007016e948b04aed3b82103a36bea41755b6cddfaf10ace3c6ef"
	cs := &changeset.ChangeSet{Base: changeset.Rev{Tree: "base1"}, Files: []*changeset.FileChange{
		{Status: changeset.Added, NewPath: "big.bin", Content: changeset.Huge,
			New:     changeset.Entry{Mode: changeset.ModeFile, Size: 30 << 20},
			Changes: []changeset.Change{{Kind: changeset.KindAdd, Path: "big.bin", NewMode: changeset.ModeFile, Content: changeset.Huge, NewOID: sum}}},
	}}
	s, err := Open(NewMemStore(), build(t, cs), Options{})
	if err != nil {
		t.Fatal(err)
	}
	d := s.Doc()
	if !d.Complete() {
		t.Fatal(d.Covered())
	}
	it := d.Items[0]
	if !strings.Contains(it.Unmarkable, "content not held") || !strings.Contains(it.Unmarkable, sum) {
		t.Fatalf("not said: %q", it.Unmarkable)
	}
	if err := s.Mark(it.Content); err == nil {
		t.Error("Mark marked content not held")
	}
	// The text names what it does not hold, by its SHA-256.
	if text := Text(it.Lines()); !strings.Contains(text, "content not held") || !strings.Contains(text, "SHA-256 "+sum) {
		t.Errorf("the item does not name its content by SHA-256 %s:\n%s", sum, text)
	}
}
