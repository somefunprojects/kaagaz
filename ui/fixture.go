package ui

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// NewScratchWorkspace makes dir a small git working tree holding files
// (slash-separated path → content) with one commit of exactly those files,
// and returns that commit's id: the session base of a demo. It writes the
// objects itself (loose, SHA-1); no git command runs. dir must not hold a
// .git already.
func NewScratchWorkspace(dir string, files map[string]string) (commit string, err error) {
	git := filepath.Join(dir, ".git")
	if _, err := diskguard.Lstat(git); err == nil {
		return "", fmt.Errorf("%s already holds a repository", dir)
	}
	for _, d := range []string{"objects", "refs/heads"} {
		if err := diskguard.MkdirAll(filepath.Join(git, filepath.FromSlash(d)), 0o755); err != nil {
			return "", err
		}
	}
	for p, data := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := diskguard.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return "", err
		}
		if err := diskguard.WriteFile(full, []byte(data), 0o644); err != nil {
			return "", err
		}
	}
	tree, err := writeTree(git, "", files)
	if err != nil {
		return "", err
	}
	who := "kaagaz demo <demo@localhost> 1700000000 +0000"
	commit, err = writeObject(git, "commit", []byte("tree "+tree+"\nauthor "+who+"\ncommitter "+who+"\n\nsession base\n"))
	if err != nil {
		return "", err
	}
	if err := diskguard.WriteFile(filepath.Join(git, "refs", "heads", "main"), []byte(commit+"\n"), 0o644); err != nil {
		return "", err
	}
	if err := diskguard.WriteFile(filepath.Join(git, "config"), []byte("[core]\n\trepositoryformatversion = 0\n\tbare = false\n"), 0o644); err != nil {
		return "", err
	}
	if err := writeIndex(git, files); err != nil {
		return "", err
	}
	return commit, diskguard.WriteFile(filepath.Join(git, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
}

// writeIndex writes an index (version 2) that stages exactly the commit's
// files, as a fresh clone has. Without one a reader of the repository sees
// every file staged for removal: the workspace facts the review shows would
// be about the fixture's missing index, not about the session. Stat fields
// are zero but for mode and size, so git re-reads the files to compare.
func writeIndex(git string, files map[string]string) error {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var b bytes.Buffer
	b.WriteString("DIRC")
	binary.Write(&b, binary.BigEndian, uint32(2))
	binary.Write(&b, binary.BigEndian, uint32(len(paths)))
	for _, p := range paths {
		id, err := gitobj.HashObject(gitobj.SHA1, "blob", []byte(files[p]))
		if err != nil {
			return err
		}
		raw, err := hex.DecodeString(id)
		if err != nil {
			return err
		}
		start := b.Len()
		var stat [10]uint32
		stat[6], stat[9] = 0o100644, uint32(len(files[p]))
		binary.Write(&b, binary.BigEndian, stat)
		b.Write(raw)
		binary.Write(&b, binary.BigEndian, uint16(min(len(p), 0xfff)))
		b.WriteString(p)
		for n := b.Len() - start; ; n++ { // one to eight NULs, to a multiple of 8
			b.WriteByte(0)
			if (n+1)%8 == 0 {
				break
			}
		}
	}
	sum := sha1.Sum(b.Bytes())
	b.Write(sum[:])
	return diskguard.WriteFile(filepath.Join(git, "index"), b.Bytes(), 0o644)
}

// writeTree writes the tree of the files under prefix ("" or "dir/").
func writeTree(git, prefix string, files map[string]string) (string, error) {
	type ent struct {
		name, mode, id string
		dir            bool
	}
	var ents []ent
	seen := map[string]bool{}
	for p, data := range files {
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
			id, err := writeTree(git, prefix+name+"/", files)
			if err != nil {
				return "", err
			}
			ents = append(ents, ent{name, "40000", id, true})
			continue
		}
		id, err := writeObject(git, "blob", []byte(data))
		if err != nil {
			return "", err
		}
		ents = append(ents, ent{rest, "100644", id, false})
	}
	key := func(e ent) string { // git sorts a directory as if its name ended in "/"
		if e.dir {
			return e.name + "/"
		}
		return e.name
	}
	sort.Slice(ents, func(i, j int) bool { return key(ents[i]) < key(ents[j]) })
	var b bytes.Buffer
	for _, e := range ents {
		raw, err := hex.DecodeString(e.id)
		if err != nil {
			return "", err
		}
		b.WriteString(e.mode + " " + e.name + "\x00")
		b.Write(raw)
	}
	return writeObject(git, "tree", b.Bytes())
}

func writeObject(git, typ string, data []byte) (string, error) {
	id, err := gitobj.HashObject(gitobj.SHA1, typ, data)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(git, "objects", id[:2])
	if err := diskguard.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, id[2:])
	if _, err := diskguard.Stat(p); err == nil {
		return id, nil
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	fmt.Fprintf(w, "%s %d\x00", typ, len(data))
	w.Write(data)
	if err := w.Close(); err != nil {
		return "", err
	}
	return id, diskguard.WriteFile(p, z.Bytes(), 0o444)
}
