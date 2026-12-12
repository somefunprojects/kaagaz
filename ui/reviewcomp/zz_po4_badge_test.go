package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

const po4CapOld = "package cap\n\nfunc Cap() int { return 1 }\n"
const po4CapNew = "package cap\n\nfunc Cap() int { return 2 } //nolint\n"

// po4HeadBadges is the badge of every file head of path in snap (a file
// split into several items or runs has a head for each).
func po4HeadBadges(snap *Snapshot, path string) []string {
	var out []string
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadFile {
			continue
		}
		ri := snap.ItemOf(it.ID)
		if ri == nil || (ri.NewPath != path && ri.OldPath != path) {
			continue
		}
		b := ""
		for _, c := range it.Head.Cells {
			switch c.Text {
			case "line endings changed", "byte order mark changed", "line endings and byte order mark changed":
				b = c.Text
			}
		}
		out = append(out, b)
	}
	return out
}

func po4Doc(t *testing.T, data []byte) *view.Document {
	t.Helper()
	d, err := view.NewDocumentBytes(data, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// TestZZPO4LiveToPastCapKeepsStaleLiveBadge: a live file whose tint says a
// badge, then a reload in which its change no longer has that badge (the
// base moved, or the file was fixed on disk) and the file is now past
// MaxFiles. The live file's head for the new change says nothing. The copy's
// head says the old live tint's badge: badgeOf finds the last build's live
// tint (owned=false, in s.tints) by path before copyBadge, whatever its
// change or revision. That tint is dropped at commit, so SettleTints never
// names the file again; and once the copy is painted its new tint starts
// saidBadge at copyBadge(fc) ("") — not at what the head shows — so its ""
// equals saidBadge and the head is never re-made. A false badge that never
// clears (until some other Patch names the file).
//
// Not new in c826cbb8d (bd906c819 behaves the same); on r117-b-paint-only.
//
// Promise: a copy's head never says a badge the live file's head for the
// same change would not say, before or after paint.
func TestZZPO4LiveToPastCapKeepsStaleLiveBadge(t *testing.T) {
	const B = "\xef\xbb\xbf"
	cases := []struct {
		name       string
		old1, new1 string // the first change, shown live
		old2, new2 string // the reloaded change, past the cap
		buf1, buf2 string // the live buffer then and now
	}{
		{"base_moved_bom", "a\nb\nc\n", B + "a\nb\nc\nd\n", B + "a\nb\nc\n", B + "a\nb\nc\nd\n", B + "a\nb\nc\nd\n", B + "a\nb\nc\nd\n"},
		{"bom_removed_on_disk", "a\nb\nc\n", B + "a\nb\nc\nd\n", "a\nb\nc\n", "a\nb\nc\nd\n", B + "a\nb\nc\nd\n", "a\nb\nc\nd\n"},
		{"crlf_restored_on_disk", "a\r\nb\r\nc\r\n", "a\nb\nc\nd\n", "a\r\nb\r\nc\r\n", "a\r\nb\r\nc\r\nd\r\n", "a\nb\nc\nd\n", "a\r\nb\r\nc\r\nd\r\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dCap := view.NewDocument(po4CapNew, buffer.Options{})
			t.Cleanup(dCap.Close)
			doc1 := buildReviewDocWithDeletes(t,
				map[string]string{"a_cap.go": po4CapOld, "z_file.txt": tc.old1},
				map[string]string{"a_cap.go": po4CapNew, "z_file.txt": tc.new1})
			doc2 := buildReviewDocWithDeletes(t,
				map[string]string{"a_cap.go": po4CapOld, "z_file.txt": tc.old2},
				map[string]string{"a_cap.go": po4CapNew, "z_file.txt": tc.new2})

			// the live file's head for the reloaded change
			ctl := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_file.txt": po4Doc(t, []byte(tc.buf2))}})
			t.Cleanup(ctl.Close)
			opts := tintOpts(tintTheme())
			ctl.Update(doc2, opts)
			settle(t, ctl, doc2, opts)
			want := badgeInHead(ctl.Current(), "z_file.txt")

			mb := &memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_file.txt": po4Doc(t, []byte(tc.buf1))}}
			src := New(mb)
			t.Cleanup(src.Close)
			src.Update(doc1, opts)
			settle(t, src, doc1, opts)
			first := badgeInHead(src.Current(), "z_file.txt")
			if first == "" || first == want {
				t.Fatalf("premise: live head for the first change = %q, for the reloaded one %q; want them to differ", first, want)
			}

			mb.docs["z_file.txt"] = po4Doc(t, []byte(tc.buf2)) // the file as it is now on disk
			past := opts
			past.MaxFiles = 1
			src.Update(doc2, past)
			if got := po4HeadBadges(src.Current(), "z_file.txt"); len(got) == 0 || got[0] != want {
				t.Errorf("past the cap, unpainted: heads say %q; the live file's head says %q (live head before the reload: %q)", got, want, first)
			}
			for _, it := range findFileTextItems(src.Current(), "z_file.txt") {
				if it.Text.Doc == nil && it.Text.EnsureDoc != nil {
					it.Text.EnsureDoc()
				}
			}
			settle(t, src, doc2, past)
			if got := po4HeadBadges(src.Current(), "z_file.txt"); len(got) == 0 || got[0] != want {
				t.Errorf("past the cap, painted and settled: heads say %q; the live file's head says %q", got, want)
			}
		})
	}
}
