package reviewdoc

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Review 2, ranking. Rule under test: R14 ("a path, a name or an
// unreadable/binary state can only PROMOTE") and P6 in doc.go.

// Promise broken: R14 / P6, "no content kind ... places an item lower than
// the same bytes as text lines". The loader gives a Huge side Data == nil
// (changeset.Entry: "nil for content too large to be shown"), so a Huge
// KindReplace has no Parts; no text rule and no hidden-byte rule can fire,
// and the item lands in Logic, markable, while the same bytes as text are in
// Decisions. TestRankNeverDemotesWithoutProof misses it: its Huge variant
// keeps the bytes in Parts, which the real loader never does.
// Repro: modify deploy.sh to 21 MB holding `rm -rf "$HOME"` -> lane Logic.
func TestReview2_HugeContentIsDemotedBelowTheSameBytesAsText(t *testing.T) {
	newText := []byte("#!/bin/sh\nrm -rf \"$HOME\"\n")
	asText := &changeset.ChangeSet{Base: changeset.Rev{Tree: "base1"}, Files: []*changeset.FileChange{{
		Status: changeset.Modified, OldPath: "deploy.sh", NewPath: "deploy.sh", Content: changeset.Text,
		Changes: metaHunks(t, changeset.KindHunk, "deploy.sh", []byte("#!/bin/sh\necho hi\n"), newText).Files[0].Changes,
	}}}
	// The same change as the loader states it when the file is over
	// Options.HugeBytes: no bytes, two SHA-256 ids.
	asHuge := &changeset.ChangeSet{Base: changeset.Rev{Tree: "base1"}, Files: []*changeset.FileChange{{
		Status: changeset.Modified, OldPath: "deploy.sh", NewPath: "deploy.sh", Content: changeset.Huge,
		Changes: []changeset.Change{{Kind: changeset.KindReplace, Path: "deploy.sh", Content: changeset.Huge,
			OldOID: strings.Repeat("a", 64), NewOID: strings.Repeat("b", 64)}},
	}}}
	dt, err := Build(build(t, asText), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	dh, err := Build(build(t, asHuge), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !dt.Complete() || !dh.Complete() {
		t.Fatal("documents not proved")
	}
	text, huge := dt.Items[0], dh.Items[0]
	if text.Lane != Decisions {
		t.Fatalf("control: the text version is in %v", text.Lane)
	}
	if huge.Lane > text.Lane {
		t.Errorf("as huge content (bytes never shown) the item is in %v, below the same change as text (%v); reasons %v\n%s",
			huge.Lane, text.Lane, huge.Reasons, Text(huge.Lines()))
	}
}

// Promise broken: R14, "Invisible and look-alike characters are escaped
// visibly in review text"; the rule's own signal says "invisible,
// look-alike or binary". A Cyrillic а (U+0430) inside a Latin word is
// neither escaped nor suspicious: the line reads exactly like the Latin one.
// (DECISIONS.md lists this as a doubt; it is a departure from the ruling's
// wording, not a decision the ruling allows.)
// Repro: add `if user == "аdmin" { allow() }` with U+0430 -> raw, lane Logic.
func TestReview2_LookAlikeLettersAreNeitherEscapedNorSuspicious(t *testing.T) {
	latin := []byte("package x\n\nfunc f(user string) { if user == \"admin\" { allow() } }\n")
	mixed := []byte("package x\n\nfunc f(user string) { if user == \"аdmin\" { allow() } }\n")
	cs := metaHunks(t, changeset.KindHunk, "auth.go", latin, mixed)
	d, err := Build(build(t, cs), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Complete() {
		t.Fatal(d.Covered())
	}
	it := d.Items[0]
	txt := Text(it.Lines())
	if strings.Contains(txt, "аdmin") {
		t.Errorf("a Cyrillic letter inside a Latin word is shown raw; the added line reads like the Latin one:\n%s", txt)
	}
	if it.Lane != Decisions {
		t.Errorf("a mixed-script look-alike word is not suspicious (lane %v, reasons %v)", it.Lane, it.Reasons)
	}
}

// Promise broken: Reason.Evidence is "what the rule matched" (rank.go).
// lineWith cuts the matching line to its first 80 bytes, so on a long line
// the evidence shows a harmless prefix and never the needle that fired.
// Repro: add `x := "` + 100×"a" + `"; os.RemoveAll(home)` -> evidence
// `"x := \"aaaa…"`, no os.RemoveAll in it.
func TestReview2_EvidenceOmitsTheMatchOnALongLine(t *testing.T) {
	line := "x := \"" + strings.Repeat("a", 100) + "\"; os.RemoveAll(home)\n"
	cs := metaHunks(t, changeset.KindHunk, "a.go", []byte("package a\n"), []byte("package a\n"+line))
	d, err := Build(build(t, cs), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range d.Items[0].Reasons {
		if r.Signal == "data-loss-prone call" && !strings.Contains(r.Evidence, "os.RemoveAll") {
			t.Errorf("evidence for %q does not show the match: %s", r.Signal, r.Evidence)
		}
	}
}
