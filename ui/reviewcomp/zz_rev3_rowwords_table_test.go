package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// SMALL (kinds no longer produced: KindWorktree, KindName, KindIgnored).
// rowWords has no words for them: with no Detail the row is "", with one it
// starts ", ". TestZZRowWordsTable sets Detail "d" always, so it passes
// on ", d".
func TestZZRev3RowWordsKindWithoutWords(t *testing.T) {
	b := &builder{}
	for k := changeset.KindAdd; k <= changeset.KindUnexamined; k++ {
		for _, d := range []string{"", "d"} {
			it := &reviewdoc.Item{NewPath: "p", Excerpts: []reviewdoc.Excerpt{{Kind: k, Path: "p", Detail: d}}}
			if w := b.rowWords(it, 0); w == "" || strings.HasPrefix(w, ",") {
				t.Errorf("%v detail %q: %q", k, d, w)
			}
		}
	}
}
