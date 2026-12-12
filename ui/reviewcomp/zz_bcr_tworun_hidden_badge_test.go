package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func bcrLoadDoc(t *testing.T, root, baseID string) *reviewdoc.Doc {
	t.Helper()
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return sess.Doc()
}

func bcrWrite(t *testing.T, root, rel, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, rel), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func bcrFileChange(doc *reviewdoc.Doc, newPath string) *changeset.FileChange {
	for _, fc := range doc.Ledger.ChangeSet.Files {
		if fc.NewPath == newPath {
			return fc
		}
	}
	return nil
}

// bcrSettle runs the UI's frame-settle loop: SettleTints, then Patch (falling
// back to Update only when Patch refuses). When SettleTints returns empty and
// no tint is busy, no rebuild happens.
func bcrSettle(t *testing.T, src *Source, doc *reviewdoc.Doc, opts Options) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		names := src.SettleTints()
		if len(names) > 0 {
			if !src.Patch(doc, opts, Change{Tail: -1, Names: names}) {
				src.Update(doc, opts)
			}
		}
		if !src.TintsBusy() && len(names) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("premise: tints never settled")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func bcrHeadBadges(snap *Snapshot, path string) []string {
	var out []string
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadFile {
			continue
		}
		ri := snap.ItemOf(it.ID)
		if ri == nil || ri.NewPath != path {
			continue
		}
		b := ""
		for _, c := range it.Head.Cells {
			if strings.Contains(c.Text, "line endings") || strings.Contains(c.Text, "byte order mark") ||
				strings.Contains(c.Text, badgeApprox) || strings.Contains(c.Text, badgeFailed) {
				b = c.Text
			}
		}
		out = append(out, b)
	}
	return out
}

// TestZZBCRTwoRunCopiedToRenamedHidesRun0TrueBadge (BIG):
// A past-cap painted copy z_file.go (CRLF base -> LF target, BaseText set) has
// two runs separated by m_mid.go: Run 0 starts with an untintable fallbackCopy
// item (One(), look-alike + //nolint) followed by a tinted copy item (two(),
// //nolint); Run 1 holds the Routine items (whole-file rename + package).
//
// When a_src.go is deleted (Copied -> Renamed on the same BaseText.Key and
// bytes) and Update(doc2, opts) runs:
//  1. Run 0's fileHead runs before two() creates the fresh tint t2 in b.tints.
//     badgeOf skips s.tints's t1 (t1.fc is Copied, !sameCopyFC) and emits "".
//  2. two() then runs makeTint -> fresh t2 (fc=Renamed), sync-diffs it to
//     "line endings changed", without calling fileHead (same title).
//  3. After m_mid.go, Run 1's fileHead calls badgeOf, finds t2 in b.tints,
//     emits "line endings changed" on Run 1, AND sets t2.saidBadge = t2.badge()
//     (tint.go:1258, because !b.patch).
//  4. SettleTints then sees t2.badge() == t2.saidBadge and returns empty, so
//     Run 0's file head permanently hides the true "line endings changed" badge
//     until the next full rebuild.
func TestZZBCRTwoRunCopiedToRenamedHidesRun0TrueBadge(t *testing.T) {
	root := t.TempDir()
	capOld := "package cap\n\nfunc Cap() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\te := 5\n\tf := 6\n\treturn a + b + c + d + e + f\n}\n"
	capNew := "package cap\n\nfunc Cap() int {\n\ta := 10 // p\u0430y //nolint\n\tb := 2\n\tc := 3\n\td := 4\n\te := 5\n\tf := 60\n\treturn a + b + c + d + e + f\n}\n"
	baseSrc := "package z\r\n\nfunc One() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\treturn a + b + c + d\n}\n\nfunc two() int {\n\te := 5\n\tf := 6\n\tg := 7\n\th := 8\n\treturn e + f + g + h\n}\n"
	modSrc := "package z\r\n\nfunc One() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 40\n\treturn a + b + c + d\n}\n\nfunc two() int {\n\te := 5\n\tf := 6\n\tg := 7\n\th := 8\n\treturn e + f + g + h\n}\n"
	copyNew := "package z\n\nfunc One() int {\n\ta := 1\n\tb := 2 // p\u0430y //nolint\n\tc := 3\n\td := 4\n\treturn a + b + c + d\n}\n\nfunc two() int {\n\te := 5\n\tf := 6\n\tg := 7\n\th := 80 //nolint\n\treturn e + f + g + h\n}\n"
	midOld := "package m\n\nfunc Mid() int { return 1 }\n"
	midNew := "package m\n\nfunc Mid() int { return 2 } //nolint\n"

	bcrWrite(t, root, "a_cap.go", capOld)
	bcrWrite(t, root, "a_src.go", baseSrc)
	bcrWrite(t, root, "m_mid.go", midOld)
	baseID := gitCommitBase(t, root)

	bcrWrite(t, root, "a_cap.go", capNew)
	bcrWrite(t, root, "a_src.go", modSrc)
	bcrWrite(t, root, "m_mid.go", midNew)
	bcrWrite(t, root, "z_file.go", copyNew)

	doc1 := bcrLoadDoc(t, root, baseID)
	if fc := bcrFileChange(doc1, "z_file.go"); fc == nil || fc.Status != changeset.Copied || fc.OldPath != "a_src.go" {
		t.Fatalf("premise: doc1 z_file.go = %+v, want Copied from a_src.go", fc)
	}

	dCap := view.NewDocument(capNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)

	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	opts.Base = &BaseText{
		Key:  baseID,
		Read: func(context.Context, string, int64) ([]byte, error) { return []byte(baseSrc), nil },
	}

	src.Update(doc1, opts)
	po5PaintCopy(t, src.Current(), "z_file.go")
	bcrSettle(t, src, doc1, opts)
	got1 := bcrHeadBadges(src.Current(), "z_file.go")
	if len(got1) < 2 {
		t.Fatalf("premise: Copied badges = %q, want >=2 heads", got1)
	}
	for i, b := range got1 {
		if b != "line endings changed" {
			t.Fatalf("premise: Copied head[%d] = %q (all=%q), want all [line endings changed]", i, b, got1)
		}
	}

	// Delete a_src.go: z_file.go turns Copied -> Renamed with the same BaseText.Key and bytes.
	if err := os.Remove(filepath.Join(root, "a_src.go")); err != nil {
		t.Fatal(err)
	}
	doc2 := bcrLoadDoc(t, root, baseID)
	if fc := bcrFileChange(doc2, "z_file.go"); fc == nil || fc.Status != changeset.Renamed || fc.OldPath != "a_src.go" {
		t.Fatalf("premise: doc2 z_file.go = %+v, want Renamed from a_src.go", fc)
	}

	// Single normal reload followed by the UI's settle loop.
	src.Update(doc2, opts)
	bcrSettle(t, src, doc2, opts)

	got2 := bcrHeadBadges(src.Current(), "z_file.go")
	if len(got2) != 2 || got2[0] != "line endings changed" || got2[1] != "line endings changed" {
		t.Errorf("Renamed two-run badges after Update+settle = %q, want both [line endings changed] (Run 0 badge permanently hidden)", got2)
	}
}
