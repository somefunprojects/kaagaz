package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

func TestReadOnlyReasonFixedAndBadBytes(t *testing.T) {
	t.Run("FixedReason on bad UTF-8 says bad bytes without duplicating read-only", func(t *testing.T) {
		d, err := NewDocumentBytes([]byte("bad \xff\n"), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		d.SetFixed("")
		got := d.ReadOnlyReason()
		if !strings.Contains(got, "not valid UTF-8") || !strings.HasPrefix(got, FixedReason) {
			t.Fatalf("ReadOnlyReason = %q", got)
		}
		if strings.Count(got, FixedReason) != 1 {
			t.Fatalf("ReadOnlyReason repeated %q: %q", FixedReason, got)
		}
	})

	t.Run("custom why on bad UTF-16 preserves both reasons", func(t *testing.T) {
		d, err := NewDocumentBytes([]byte("\xff\xfeh\x00\x00\xd8"), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		d.SetFixed("outside file")
		got := d.ReadOnlyReason()
		if !strings.Contains(got, "outside file") || !strings.Contains(got, "not valid UTF-16") {
			t.Fatalf("ReadOnlyReason = %q", got)
		}
	})
}
