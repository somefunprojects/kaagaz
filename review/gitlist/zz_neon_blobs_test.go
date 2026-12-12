package gitlist

import (
	"context"
	"strings"
	"testing"
)

// catFile.ask parses "<oid> <type> <size>" but never verifies that the
// returned <oid> matches the requested id, so a mismatched/desynced
// cat-file response silently returns the wrong file's bytes.
func TestBlobReturnsWrongBytesWhenCatFileAnswersDifferentOID(t *testing.T) {
	isolate(t)
	top := t.TempDir()
	wantID := strings.Repeat("aa", 20)
	otherID := strings.Repeat("bb", 20)
	g := fakeGit(t, answers(top, "2.50.0")+`
case "$*" in *cat-file*)
	while read cmd id; do
		if [ "$cmd" = info ]; then
			echo "`+otherID+` blob 5"
		else
			echo "`+otherID+` blob 5"
			printf 'WRONG\n'
		fi
	done;;
esac
exit 0`)

	l, err := New(context.Background(), top, Options{Git: g})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	b, err := l.Blob(context.Background(), wantID, 100)
	if err == nil {
		t.Fatalf("Blob(%s) silently returned wrong object %s's bytes %q instead of BadOutput", wantID, otherID, b)
	}
}
