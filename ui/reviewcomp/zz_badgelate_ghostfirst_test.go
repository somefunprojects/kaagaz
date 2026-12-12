package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Late review of b0076332c (builder.ghost puts its tint only where the
// build has none). The guard holds only when the item of the same document
// is built before the ghost. A ghost stands before the item when the item
// moves later on the page: b.row emits ghosts whose successor is the item
// (and ghosts after an earlier item) first, so b.tints[doc] is still nil,
// the ghost puts the old tint, and the item's makeTint returns it
// ((*tints)[doc] exists). badgeOf then skips it as of another change
// (sameCopyFC) and the head loses its real badge; the copy is painted from
// the old change's tint.
//
// Setup: z_file.go's copy keeps its text (same document, findCopyDoc) while
// its base moves so that its code item ranks after b_mid.go (a larger
// change), not before it (a //nolint added): the reader stands on it, so a
// ghost stays at the old place, before the item.

const zzBLMidBig = "package mid\n\nfunc mid() int {\n\ta := 1\n\tb := 2\n\tc := 3\n\t_ = a + b + c\n\treturn 1\n}\n"

func TestZZBadgeLateGhostBeforeSameDocItemKeepsRealBadge(t *testing.T) {
	for _, tc := range []struct{ name, base2, want string }{
		{"bom", "\xef\xbb\xbf" + l9ZEndings + "// x\n", "byte order mark changed"},
		{"crlf_both", "package z\r\n" + l9ZEndings[len("package z\n"):] + "// x\n", "line endings changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newL9Rig(t)
			r.old["b_mid.go"] = zzBLMidBig
			r.load(l9ZEndings, false, true)
			r.want("premise, painted copy", "line endings changed")

			r.old["z_file.go"] = tc.base2
			r.loadAt(l9ZEndings, po5CardOf(t, r.src.Current(), "z_file.go"), false)
			if len(r.src.ghosts) == 0 {
				t.Fatal("premise: no ghost")
			}
			r.loadAt(l9ZEndings, 0, true)
			if len(r.src.ghosts) == 0 {
				t.Fatal("premise: the ghost went away")
			}

			// rebuilt from nothing: what the head says for this change
			c := newL9Rig(t)
			c.old["b_mid.go"] = zzBLMidBig
			c.old["z_file.go"] = tc.base2
			c.load(l9ZEndings, false, true)
			c.want("control, fresh source", tc.want)

			r.want("painted head beside a ghost of the same document standing before it", tc.want)

			// the copy is painted from this change's tint, not the ghost's
			snap := r.src.Current()
			var fc *changeset.FileChange
			for i := range snap.Len() {
				if ri := snap.ItemOf(snap.Item(i).ID); ri != nil && ri.NewPath == "z_file.go" {
					fc = ri.FileChange()
					break
				}
			}
			for _, it := range findFileTextItems(snap, "z_file.go") {
				if it.Text.Doc == nil {
					continue
				}
				r.src.mu.Lock()
				tn := r.src.tints[it.Text.Doc]
				r.src.mu.Unlock()
				if tn != nil && tn.owned && !sameCopyFC(tn.fc, fc) {
					t.Errorf("z_file.go copy painted by a tint of an earlier change (the ghost's)")
				}
			}
		})
	}
}
