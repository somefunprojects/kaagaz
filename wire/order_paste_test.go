package wire

import "testing"

// The answer to an order pastes back as it is: its places are stops, its
// count lines and its changes with no lines (a rename last) are nothing,
// not a note and not a paragraph with no stop under it.
func TestParseOrderReadsTheAnswer(t *testing.T) {
	answer := "order set: 1 stops, 0 context\n" +
		"not covered (4; first 3 here, --all lists every one):\n" +
		"  edit_new.txt (rename)\n" +
		"  base:edit_old.txt:3-4\n" +
		"  edit_new.txt:3\n" +
		"  pure_new.txt (rename)\n"
	title, parts, ps := ParseOrder("edit_new.txt:4\n\n" + answer)
	if len(ps) > 0 || title != "" {
		t.Fatalf("refused: %q %v", title, ps)
	}
	var got []string
	for _, p := range parts {
		if p.Text != "" {
			t.Errorf("stop %s has the note %q", OrderStop(p), p.Text)
		}
		got = append(got, OrderStop(p))
	}
	if want := "edit_new.txt:4 base:edit_old.txt:3-4 edit_new.txt:3"; joinStops(got) != want {
		t.Fatalf("stops %q, want %q", joinStops(got), want)
	}
	// only lines with no stop: nothing, the empty order
	if _, parts, ps := ParseOrder("order set: 1 stops, 0 context\nnot covered (1):\n  pure_new.txt (rename)\n"); len(parts) != 0 || len(ps) != 0 {
		t.Fatalf("no stops: %v %v", parts, ps)
	}
	// a note that is prose stays a note
	if _, parts, ps := ParseOrder("Reads the config (once).\nsrv/a.go:3\n"); len(ps) != 0 || len(parts) != 1 || parts[0].Text != "Reads the config (once)." {
		t.Fatalf("prose note: %v %v", parts, ps)
	}
}

func joinStops(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += " "
		}
		out += x
	}
	return out
}
