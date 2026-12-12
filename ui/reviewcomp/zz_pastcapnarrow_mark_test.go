package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Review of the narrow past-cap form (reviewer, 2026-12-07): the
// non-reload case of zz_pastcapnarrow_nonreload through the ui's own
// paths. MaxFiles 2: c00, c01 read with unsaved edits at the build, c02,
// c03... clean (c02 counted, under the cap, nothing past). The typing in
// c00 and c01 is undone (or saved with the disk's text: no reload comes),
// and the last file's clean tab lags the agent's write. Then the person
// marks an item (Session.Mark, a Patch of the rows it changed), or a
// read lands (Patch with Change.Names). A rebuild counts c00 and c01 and
// puts c02 past the cap; the patch must not leave c02 live and its
// lagging tab unguarded.

func pcnSession(t *testing.T, old, now map[string]string) *reviewdoc.Session {
	t.Helper()
	root := t.TempDir()
	write := func(files map[string]string) {
		for rel, body := range files {
			if err := os.WriteFile(filepath.Join(root, rel), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(old)
	baseID := gitCommitBase(t, root)
	write(now)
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
	return sess
}

func pcnMarkRig(t *testing.T) (*sbRig, *reviewdoc.Session) {
	const max = 2
	r := newSBRig(t, max, 3, []string{"c00.go", "c01.go"}, nil, nil)
	sess := pcnSession(t, r.old, r.now)
	r.doc = sess.Doc()
	// the last file's clean tab lags (old text); the build is of it
	r.bufs.docs["c02.go"] = view.NewDocument(r.old["c02.go"], buffer.Options{})
	r.patched.Update(r.doc, r.opts)
	r.check("build, c02's tab lagging")
	// the typing in c00 and c01 undone: no file changes on disk, no reload
	for _, p := range []string{"c00.go", "c01.go"} {
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
	}
	return r, sess
}

func TestZZPastCapNarrowEditsGoneThenMark(t *testing.T) {
	for _, mark := range []string{"c00.go", "c01.go", "c02.go"} {
		t.Run(mark, func(t *testing.T) {
			r, sess := pcnMarkRig(t)
			var c reviewdoc.ContentID
			for _, it := range r.doc.Items {
				if it.NewPath == mark {
					c = it.Content
				}
			}
			prev := sess.Doc()
			if err := sess.Mark(c); err != nil {
				t.Fatal(err)
			}
			next := sess.Doc()
			rows, tail, _ := next.Since(prev.Gen())
			taken := r.patched.Patch(next, r.opts, Change{Rows: rows, Tail: tail})
			if !taken {
				r.patched.Update(next, r.opts)
			}
			r.doc = next
			r.check(fmt.Sprintf("mark %s (patch taken %v)", mark, taken))
		})
	}
}

func TestZZPastCapNarrowEditsGoneThenReadLands(t *testing.T) {
	for _, name := range []string{"c00.go", "c01.go", "c02.go"} {
		t.Run(name, func(t *testing.T) {
			r, _ := pcnMarkRig(t)
			taken := r.patched.Patch(r.doc, r.opts, Change{Tail: -1, Names: []string{name}})
			if !taken {
				r.patched.Update(r.doc, r.opts)
			}
			r.check(fmt.Sprintf("a read of %s lands (patch taken %v)", name, taken))
		})
	}
}
