package reviewcomp

// Helpers for reload tests: a review of one file, an open document of it,
// an agent's write taken in, and the window an excerpt shows.

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// gitCommitBase turns dir into a small git repository whose HEAD commit holds
// every regular file and symlink currently in dir (excluding .git), returning
// that commit's SHA-1 id. Pure Go (no git subprocesses) for fast test fixtures.
func gitCommitBase(t *testing.T, dir string) string {
	t.Helper()
	type fileEntry struct {
		mode string
		im   uint32
		data []byte
	}
	files := map[string]fileEntry{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			files[rel] = fileEntry{mode: "120000", im: 0o120000, data: []byte(target)}
		case fi.Mode().IsRegular():
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			m, im := "100644", uint32(0o100644)
			if fi.Mode()&0o111 != 0 {
				m, im = "100755", 0o100755
			}
			files[rel] = fileEntry{mode: m, im: im, data: data}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	git := filepath.Join(dir, ".git")
	for _, d := range []string{"objects", "refs/heads"} {
		if err := os.MkdirAll(filepath.Join(git, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeObj := func(typ string, data []byte) string {
		id, err := gitobj.HashObject(gitobj.SHA1, typ, data)
		if err != nil {
			t.Fatal(err)
		}
		objDir := filepath.Join(git, "objects", id[:2])
		if err := os.MkdirAll(objDir, 0o755); err != nil {
			t.Fatal(err)
		}
		objPath := filepath.Join(objDir, id[2:])
		if _, err := os.Stat(objPath); err == nil {
			return id
		}
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		fmt.Fprintf(w, "%s %d\x00", typ, len(data))
		w.Write(data)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(objPath, z.Bytes(), 0o444); err != nil {
			t.Fatal(err)
		}
		return id
	}
	var writeTree func(prefix string) string
	writeTree = func(prefix string) string {
		type ent struct {
			name, mode, id string
			dir            bool
		}
		var ents []ent
		seen := map[string]bool{}
		for p, fe := range files {
			if !strings.HasPrefix(p, prefix) {
				continue
			}
			rest := p[len(prefix):]
			if i := strings.IndexByte(rest, '/'); i >= 0 {
				name := rest[:i]
				if seen[name] {
					continue
				}
				seen[name] = true
				ents = append(ents, ent{name, "40000", writeTree(prefix + name + "/"), true})
				continue
			}
			ents = append(ents, ent{rest, fe.mode, writeObj("blob", fe.data), false})
		}
		key := func(e ent) string {
			if e.dir {
				return e.name + "/"
			}
			return e.name
		}
		sort.Slice(ents, func(i, j int) bool { return key(ents[i]) < key(ents[j]) })
		var b bytes.Buffer
		for _, e := range ents {
			raw, _ := hex.DecodeString(e.id)
			b.WriteString(e.mode + " " + e.name + "\x00")
			b.Write(raw)
		}
		return writeObj("tree", b.Bytes())
	}
	tree := writeTree("")
	who := "kaagaz test <test@localhost> 1700000000 +0000"
	commit := writeObj("commit", []byte("tree "+tree+"\nauthor "+who+"\ncommitter "+who+"\n\nbase\n"))
	if err := os.WriteFile(filepath.Join(git, "refs", "heads", "main"), []byte(commit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(git, "config"), []byte("[core]\n\trepositoryformatversion = 0\n\tbare = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(git, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var idx bytes.Buffer
	idx.WriteString("DIRC")
	binary.Write(&idx, binary.BigEndian, uint32(2))
	binary.Write(&idx, binary.BigEndian, uint32(len(paths)))
	for _, p := range paths {
		fe := files[p]
		id, _ := gitobj.HashObject(gitobj.SHA1, "blob", fe.data)
		raw, _ := hex.DecodeString(id)
		start := idx.Len()
		var stat [10]uint32
		stat[6], stat[9] = fe.im, uint32(len(fe.data))
		binary.Write(&idx, binary.BigEndian, stat)
		idx.Write(raw)
		binary.Write(&idx, binary.BigEndian, uint16(min(len(p), 0xfff)))
		idx.WriteString(p)
		for n := idx.Len() - start; ; n++ {
			idx.WriteByte(0)
			if (n+1)%8 == 0 {
				break
			}
		}
	}
	sum := sha1.Sum(idx.Bytes())
	idx.Write(sum[:])
	if err := os.WriteFile(filepath.Join(git, "index"), idx.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := map[string]committedFile{}
	for p, fe := range files {
		rec[p] = committedFile{mode: fe.mode, data: fe.data}
	}
	recordCommitted(t, dir, commit, rec) // diskGit's (gitlistcache_test.go)
	return commit
}

// reviewOf is the review of name going from base to neu.
func reviewOf(t *testing.T, name, base, neu string) *reviewdoc.Doc {
	t.Helper()
	root := t.TempDir()
	p := filepath.Join(root, name)
	if err := os.WriteFile(p, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	baseID := gitCommitBase(t, root)
	if err := os.WriteFile(p, []byte(neu), 0o644); err != nil {
		t.Fatal(err)
	}
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// openFile is a document of path, written with text first.
func openFile(t *testing.T, path, text string) *view.Document {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := view.OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// writeAndReload writes text to the document's file and reloads it, as an
// agent's write is taken in by an open clean file.
func writeAndReload(t *testing.T, d *view.Document, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if !d.Reload() {
		t.Fatal("reload refused")
	}
	for end := time.Now().Add(10 * time.Second); d.Busy() || d.Buf.Snapshot().Text().String() != text; {
		if time.Now().After(end) {
			t.Fatal("the reload did not land")
		}
		time.Sleep(time.Millisecond)
	}
}

// windowOf is the window the snapshot's excerpt of doc shows at its head.
func windowOf(t *testing.T, snap *Snapshot, doc *view.Document) (view.Window, bool) {
	t.Helper()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == doc && it.Text.Window != nil {
			return it.Text.Window(doc.Buf.Snapshot())
		}
	}
	return view.Window{}, false
}

// fisLines is n lines "l00".."l(n-1)", with the lines in repl replaced.
func fisLines(n int, repl map[int]string) string {
	var b strings.Builder
	for i := range n {
		if s, ok := repl[i]; ok {
			b.WriteString(s)
		} else {
			fmt.Fprintf(&b, "l%02d", i)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
