package ui

import (
	"strings"
	"testing"
)

// kgz review order must refuse ranges extending past EOF on both sides
// (context stops, files'-side change stops, base-side stops, and unsaved
// buffers), setting nothing and keeping any prior order intact.
func TestZZNeonOrderRefusesRangesPastEOF(t *testing.T) {
	cases := []struct {
		name  string
		stop  string
		dirty bool
	}{
		{"context_to_past_eof", "other.txt:1-999\n", false},
		{"change_to_past_eof", "notes.txt:5-9999\n", false},
		{"base_deleted_to_past_eof", "base:old.txt:1-9999\n", false},
		{"base_modified_to_past_eof", "base:notes.txt:30-9999\n", false},
		{"context_unsaved_past_eof", "other.txt:999-1000\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newOrderRig(t)
			if _, err := r.order("notes.txt:5-6\n"); err != nil {
				t.Fatal(err)
			}
			before := r.w.rv.agent
			if tc.dirty {
				tab := r.w.tabs["other.txt"]
				if tab == nil {
					t.Fatal("other.txt not open")
				}
				agentInsert(t, tab.doc.Buf, 0, "edited ")
				r.frames()
			}
			got, err := r.order(tc.stop)
			if err == nil {
				t.Fatalf("accepted range past EOF %q:\n%s", strings.TrimSpace(tc.stop), got)
			}
			if r.w.rv.agent != before {
				t.Fatal("refused order replaced the prior order")
			}
		})
	}
}
