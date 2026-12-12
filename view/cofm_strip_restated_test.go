package view

import (
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Restated by the manager (2026-12-04) from TestZZCofmReopenDeletedStripOffersReload
// (zz_cofm_review_test.go): the original checked the whole strip for "Reload",
// and the strip carries the question, whose path holds the test's temp folder,
// named after the test ("...OffersReload..."). The promise kept: a reopened
// tab's deleted-file question puts no Reload key in the strip.
func TestCofmReopenDeletedStripHasNoReloadKey(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	<-zzLook(d)
	d.WaitSave()
	cofPress(d)
	if _, why := d.Status(); why != reopenDeletedText(p) {
		t.Fatalf("premise: expected reopenDeletedText, got %q", why)
	}
	ed := NewEditor(d, port.FontSpec{})
	ed.KeyName = func(cmd string) string { return cmd }
	note, _ := ed.notes()
	if strings.Contains(note, "file.reload") {
		t.Fatalf("key strip offers the Reload key for a deleted file: %q", note)
	}
	if !strings.HasSuffix(note, "Save As") {
		t.Fatalf("key strip should end with Save As: %q", note)
	}
}
