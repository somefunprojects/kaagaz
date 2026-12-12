package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// SMALL (view/document.go:459): with roWhy a bitmask, SetFixed on a file
// that could not be decoded now sets both bits (before fix-dc2 Fix was a
// no-op there). ReadOnlyReason checks Fixed() first and returns only the
// SetFixed word, so an outside (lib) file or a review snapshot with bad
// bytes no longer says its text is not its bytes ("bad bytes shown as �").
// ui/mbuf/mbuf.go:756 then shows that U+FFFD text as "a fixed file's text
// is its bytes", which is false for this case, and ui/reviewcomp's fileWhy
// ("invalid UTF-8") is no longer reached for it.
func TestZZDC2Rev2FixedBadBytesReasonSaysBadBytes(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "lib.go")
	if err := os.WriteFile(p, []byte("bad \xff\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := OpenDocument(context.Background(), &filestore.Local{Poll: time.Hour}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	before := d.ReadOnlyReason()
	if !strings.Contains(before, "not valid UTF-8") {
		t.Fatalf("premise: reason before SetFixed = %q", before)
	}
	d.SetFixed("outside file")
	if !d.Buf.Snapshot().Fixed() {
		t.Fatalf("premise: SetFixed did not fix")
	}
	if got := d.ReadOnlyReason(); !strings.Contains(got, "not valid UTF-8") {
		t.Fatalf("ReadOnlyReason of a fixed file with bad bytes = %q: the bad-bytes reason (%q) is lost", got, before)
	}
}

// Passes on fix-dc2 (kept as a guard): a fixed document whose file had bad
// bytes stays fixed and unsaveable through a reload that brings valid text,
// and a plain bad-bytes document (never fixed) still becomes editable.
func TestZZDC2Rev2FixedBadBytesReloadStaysFixed(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, fixed := range []bool{true, false} {
		p := filepath.Join(top, map[bool]string{true: "f.go", false: "p.go"}[fixed])
		if err := os.WriteFile(p, []byte("bad \xff\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		d, err := OpenDocument(context.Background(), &filestore.Local{Poll: time.Hour}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		if fixed {
			d.SetFixed("outside file")
		}
		if err := os.WriteFile(p, []byte("good\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := d.TryReload(); err != nil {
			t.Fatalf("fixed=%v: TryReload: %v", fixed, err)
		}
		d.WaitSave()
		s := d.Buf.Snapshot()
		if s.Text().String() != "good\n" {
			t.Fatalf("fixed=%v: text after reload = %q", fixed, s.Text().String())
		}
		if s.Fixed() != fixed || s.ReadOnly() != fixed {
			t.Fatalf("fixed=%v: after reload Fixed=%v ReadOnly=%v", fixed, s.Fixed(), s.ReadOnly())
		}
		if fixed && d.Save(true) {
			t.Fatalf("a fixed document started a save")
		}
		d.WaitSave()
		if got, _ := os.ReadFile(p); string(got) != "good\n" {
			t.Fatalf("fixed=%v: file = %q", fixed, got)
		}
	}
}
