package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// Promise under review (R117b F3): the banner counts exactly what changed
// since the person last viewed, whatever the reload order or coalescing.
// So two reloads seen one after the other say what one coalesced reload of
// the same two steps says: the banner is a function of (last viewed doc,
// current doc), not of how many reloads came between.
//
// Each case starts from notes.md at v1 with its one item ticked (viewed),
// then reloads through the given working-tree states. "" in a state removes
// the file.
func TestZZR117bsnap2BannerIsViewedVersusNow(t *testing.T) {
	type state map[string]string // file -> text ("" = absent)
	cases := []struct {
		name  string
		steps []state
		want  string // what the coalesced (viewed -> last) reload says
	}{
		{
			// The agent edits the same function twice before the person looks:
			// one item changed, not two.
			name: "same item changed twice",
			steps: []state{
				{"notes.md": "# Notes\nv2\n"},
				{"notes.md": "# Notes\nv3\n"},
			},
			want: "1 item changed since last viewed (1 ticked)",
		},
		{
			// Changed and changed back: nothing differs from what was viewed.
			name: "changed then reverted",
			steps: []state{
				{"notes.md": "# Notes\nv2\n"},
				{"notes.md": "# Notes\nv1\n"},
			},
			want: "",
		},
		{
			// A file that came and went before the person looked: never seen,
			// never there now.
			name: "new then deleted",
			steps: []state{
				{"draft.md": "# Draft\nhello\n"},
				{"draft.md": ""},
			},
			want: "",
		},
	}
	for _, tc := range cases {
		for _, usePatch := range []bool{true, false} {
			mode := "full"
			if usePatch {
				mode = "patch"
			}
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				root := t.TempDir()
				write := func(rel, s string) {
					p := filepath.Join(root, rel)
					if s == "" {
						os.Remove(p)
						return
					}
					if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				write("notes.md", "# Notes\nbase\n")
				baseID := gitCommitBase(t, root)
				load := func() *ledger.Ledger {
					cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
					if err != nil {
						t.Fatal(err)
					}
					l, err := ledger.Build(gounits.Split(cs))
					if err != nil {
						t.Fatal(err)
					}
					return l
				}
				write("notes.md", "# Notes\nv1\n")
				l0 := load()
				texts := map[string]string{"notes.md": "# Notes\nv1\n"}
				var ls []*ledger.Ledger
				for _, st := range tc.steps {
					for f, s := range st {
						write(f, s)
						texts[f] = s
					}
					ls = append(ls, load())
				}
				bufs := &lazyMemBuffers{t: t, texts: texts, docs: map[string]*view.Document{}}
				t.Cleanup(func() {
					for _, vd := range bufs.docs {
						vd.Close()
					}
				})
				run := func(steps []*ledger.Ledger) string {
					sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l0, reviewdoc.Options{})
					if err != nil {
						t.Fatal(err)
					}
					if len(sess.Doc().Items) != 1 {
						t.Fatalf("premise: want 1 item, got %d", len(sess.Doc().Items))
					}
					if err := sess.Mark(sess.Doc().Items[0].Content); err != nil {
						t.Fatal(err)
					}
					src := New(bufs)
					t.Cleanup(src.Close)
					prev := sess.Doc()
					src.Update(prev, Options{})
					for i, l := range steps {
						if err := sess.Reload(l); err != nil {
							t.Fatalf("step %d: Reload: %v", i, err)
						}
						next := sess.Doc()
						if usePatch {
							if _, ok := src.PatchReload(Options{}, PlanReload(prev, next)); !ok {
								t.Fatalf("step %d: PatchReload refused: %q", i, src.Refusal())
							}
						} else {
							src.Update(next, Options{})
						}
						prev = next
					}
					return changedBannerText(src.Current())
				}
				coal := run(ls[len(ls)-1:])
				if coal != tc.want {
					t.Fatalf("premise: coalesced reload says %q, want %q", coal, tc.want)
				}
				if got := run(ls); got != coal {
					t.Errorf("%d separate reloads say %q; one coalesced reload of the same change says %q", len(ls), got, coal)
				}
			})
		}
	}
}
