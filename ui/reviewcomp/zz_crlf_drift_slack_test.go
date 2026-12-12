package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// TestZZCRLFDriftSlackStaleAfterPatchReload checks Open Question (c): driftSet
// computes f.slack once in build(), and recheck() / sync() never grows f.slack
// when lv.setShown(sh) lengthens shown.post across a PatchReload that reuses
// cur.lives and cur.drift. An edit to the last shown context line past the old
// f.slack is then skipped by driftSet.catchUp: Drifted(cid) is true while
// ReviewedDrifted() stays 0 (false green).
func TestZZCRLFDriftSlackStaleAfterPatchReload(t *testing.T) {
	for _, tc := range []struct {
		name string
		eol  string
	}{
		{"crlf", "\r\n"},
		{"lf", "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := strings.Join([]string{
				"package p",
				"",
				"func F1() int {",
				"\treturn 1",
				"}",
				"// c1",
				"func F2() string {",
				"\treturn \"x\"",
				"}",
				"// c2",
				"// c3",
				"// c4",
			}, tc.eol) + tc.eol

			makeNew := func(f2Body string) string {
				return strings.Join([]string{
					"package p",
					"",
					"func F1() int {",
					"\treturn 2",
					"}",
					"// c1",
					"func F2() string {",
					"\treturn \"" + f2Body + "\"",
					"}",
					"// c2",
					"// c3",
					"// c4",
				}, tc.eol) + tc.eol
			}

			v1 := makeNew("s\u200b")
			dir := t.TempDir()
			fpath := filepath.Join(dir, "f.go")
			if err := os.WriteFile(fpath, []byte(v1), 0o644); err != nil {
				t.Fatal(err)
			}
			vd, err := view.OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, fpath, buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(vd.Close)

			doc1 := buildReviewDocWithDeletes(t, map[string]string{"f.go": base}, map[string]string{"f.go": v1})
			var f1CID reviewdoc.ContentID
			for _, it := range doc1.Items {
				it.State = reviewdoc.Reviewed
				if len(it.Excerpts) > 0 && len(it.Excerpts[0].Parts) > 0 && strings.Contains(string(it.Excerpts[0].Parts[0].New), "return 2") {
					f1CID = it.Content
				}
			}
			if f1CID == (reviewdoc.ContentID{}) {
				t.Fatalf("premise: F1 not found in %d items", len(doc1.Items))
			}

			src := New(&memBuffers{docs: map[string]*view.Document{"f.go": vd}})
			t.Cleanup(src.Close)
			o := Options{Context: 4}
			s := src.Update(doc1, o)
			if s.Drifted(f1CID) || s.ReviewedDrifted() != 0 {
				t.Fatalf("premise: initial Drifted=%v ReviewedDrifted=%d", s.Drifted(f1CID), s.ReviewedDrifted())
			}

			// Lengthen F2's body by 40 bytes (still a copy due to \u200b), save, and PatchReload.
			v2 := makeNew("s_0123456789012345678901234567890123456789\u200b")
			bs := vd.Buf.Snapshot()
			cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: bs.Text().Len(), Text: v2})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
				t.Fatal(err)
			}
			vd.Save(false)
			vd.WaitSave()

			doc2 := buildReviewDocWithDeletes(t, map[string]string{"f.go": base}, map[string]string{"f.go": v2})
			for _, it := range doc2.Items {
				it.State = reviewdoc.Reviewed
			}
			rel := PlanReload(doc1, doc2)
			if _, ok := src.PatchReload(o, rel); !ok {
				t.Fatalf("premise: PatchReload refused: %q", src.Refusal())
			}
			s = src.Current()
			if s.Drifted(f1CID) || s.ReviewedDrifted() != 0 {
				t.Fatalf("premise after PatchReload: Drifted=%v ReviewedDrifted=%d", s.Drifted(f1CID), s.ReviewedDrifted())
			}

			// Edit the last shown line of F1 (line 7, now past the stale f.slack):
			// on CRLF remove its '\r', on LF change the closing quote's preceding char.
			bs = vd.Buf.Snapshot()
			txt := bs.Text().String()
			var r change.Replace
			if tc.eol == "\r\n" {
				p := strings.Index(txt, "\u200b\"\r\n") + len("\u200b\"")
				r = change.Replace{Start: p, End: p + 1}
			} else {
				p := strings.Index(txt, "\u200b\"\n") + len("\u200b")
				r = change.Replace{Start: p, End: p, Text: "X"}
			}
			cs, err = change.New(bs.Text().Len(), r)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
				t.Fatal(err)
			}

			if !s.Drifted(f1CID) {
				t.Fatalf("premise: editing F1's last shown line did not drift F1")
			}
			if got := s.ReviewedDrifted(); got != 1 {
				t.Errorf("%s: after PatchReload grew shown.post, editing F1's last shown line left ReviewedDrifted()=%d, want 1 (Drifted=true; stale driftSet.slack)", tc.name, got)
			}
		})
	}
}
