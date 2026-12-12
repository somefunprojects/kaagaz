package gitlist

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestOracleRandomEdits: for random edit scripts, the rows say what git's
// own porcelain says (git diff --name-status / --numstat, git status -uall,
// git ls-tree for base ids), and every path the script changed is listed
// exactly once (as a row's path, its old path, or a file under an
// untracked folder row).
func TestOracleRandomEdits(t *testing.T) {
	seeds := 40
	if testing.Short() {
		seeds = 12
	}
	for seed := range seeds {
		t.Run(strconv.Itoa(seed), func(t *testing.T) { oracleOnce(t, uint64(seed)) })
	}
}

type kind uint8

const (
	kText kind = iota
	kBin
	kLink
	kExec
	kEmpty
)

func oracleOnce(t *testing.T, seed uint64) {
	rnd := rand.New(rand.NewPCG(seed, 99))
	dir := newRepo(t)
	kinds := map[string]kind{}
	var names []string
	lines := func(n int, tag string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "line %d of %s\n", i, tag)
		}
		return b.String()
	}
	for i := range 24 {
		name := []string{"f%d.txt", "d1/f%d.go", "d2/d3/f%d_test.go", "docs/f%d.md"}[i%4]
		name = fmt.Sprintf(name, i)
		k := kind(rnd.IntN(5))
		switch k {
		case kText:
			write(t, dir, name, lines(12+rnd.IntN(20), name))
		case kBin:
			write(t, dir, name, "\x00\x01bin"+name+strings.Repeat("\x00", 40))
		case kLink:
			if err := os.Symlink("f0.txt", filepath.Join(dir, filepath.FromSlash(name))); err != nil {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("f0.txt", filepath.Join(dir, filepath.FromSlash(name))); err != nil {
					t.Fatal(err)
				}
			}
		case kExec:
			write(t, dir, name, lines(15, name))
			os.Chmod(filepath.Join(dir, name), 0o755)
		case kEmpty:
			write(t, dir, name, "")
		}
		kinds[name] = k
		names = append(names, name)
	}
	commitAll(t, dir)

	// Each op takes files no other op took. touched: paths the script
	// changed, each of which must be listed.
	rnd.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	var touched []string
	var script []string
	abs := func(n string) string { return filepath.Join(dir, filepath.FromSlash(n)) }
	next := 0
	take := func() (string, bool) {
		if next >= len(names) {
			return "", false
		}
		next++
		return names[next-1], true
	}
	for op := range 14 {
		which := rnd.IntN(13)
		n, ok := take()
		if !ok {
			break
		}
		k := kinds[n]
		newName := fmt.Sprintf("n%d/new%d%s", op%3, op, filepath.Ext(n))
		switch which {
		case 0: // modify
			if k == kLink {
				os.Remove(abs(n))
				os.Symlink("elsewhere", abs(n))
			} else {
				f, _ := os.OpenFile(abs(n), os.O_APPEND|os.O_WRONLY, 0)
				f.WriteString("appended\n")
				f.Close()
			}
			touched = append(touched, n)
		case 1: // delete
			os.Remove(abs(n))
			touched = append(touched, n)
		case 2: // delete staged
			git(t, dir, "rm", "-q", "--", n)
			touched = append(touched, n)
		case 3: // rename, no edit
			os.MkdirAll(filepath.Dir(abs(newName)), 0o755)
			git(t, dir, "mv", "--", n, newName)
			touched = append(touched, n, newName)
		case 4: // rename with an edit
			os.MkdirAll(filepath.Dir(abs(newName)), 0o755)
			git(t, dir, "mv", "--", n, newName)
			if k == kText || k == kExec {
				f, _ := os.OpenFile(abs(newName), os.O_APPEND|os.O_WRONLY, 0)
				f.WriteString("one more\n")
				f.Close()
			}
			touched = append(touched, n, newName)
		case 5: // copy, staged
			if k == kLink {
				continue
			}
			b, _ := os.ReadFile(abs(n))
			write(t, dir, newName, string(b))
			git(t, dir, "add", "--", newName)
			touched = append(touched, newName)
		case 6: // mode change
			if k == kLink {
				continue
			}
			if k == kExec {
				os.Chmod(abs(n), 0o644)
			} else {
				os.Chmod(abs(n), 0o755)
			}
			touched = append(touched, n)
		case 7: // file <-> symlink
			os.Remove(abs(n))
			if k == kLink {
				write(t, dir, n, "now a file\n")
			} else {
				os.Symlink("f1.txt", abs(n))
			}
			touched = append(touched, n)
		case 8: // file -> folder
			os.Remove(abs(n))
			write(t, dir, n+"/inside.txt", "x\n")
			write(t, dir, n+"/deeper/two.txt", "y\n")
			touched = append(touched, n, n+"/inside.txt", n+"/deeper/two.txt")
		case 9: // emptied
			if k == kLink || k == kEmpty {
				continue
			}
			os.WriteFile(abs(n), nil, 0o644)
			touched = append(touched, n)
		case 10: // binary edit
			if k == kLink { // writing would go through the link
				continue
			}
			os.WriteFile(abs(n), []byte("\x00changed\x00"+n), 0o644)
			touched = append(touched, n)
		case 11: // a new untracked file, alone or in a new folder
			if rnd.IntN(2) == 0 {
				write(t, dir, fmt.Sprintf("u%d.txt", op), "u\n")
				touched = append(touched, fmt.Sprintf("u%d.txt", op))
			} else {
				for j := range 3 {
					p := fmt.Sprintf("udir%d/sub/%d.txt", op, j)
					write(t, dir, p, "u\n")
					touched = append(touched, p)
				}
			}
		case 12: // an added empty file, staged
			write(t, dir, newName, "")
			git(t, dir, "add", "--", newName)
			touched = append(touched, newName)
		}
		script = append(script, fmt.Sprintf("%d:%s", which, n))
	}
	_, res := list(t, dir, Options{})
	t.Logf("script %v", script)

	// Every row's path at most once.
	seen := map[string]bool{}
	for _, r := range res.Rows {
		if seen[r.Path] {
			t.Errorf("%q listed twice", r.Path)
		}
		seen[r.Path] = true
	}

	// Rows against git's porcelain.
	type want struct {
		status       string
		old          string
		added, del   string
		counted      bool
		fromNameStat bool
	}
	wants := map[string]*want{}
	tok := strings.Split(git(t, dir, "diff", "--name-status", "-z", "-M", "HEAD"), "\x00")
	for i := 0; i+1 < len(tok); {
		st := tok[i]
		if st == "" {
			break
		}
		if st[0] == 'R' || st[0] == 'C' {
			wants[tok[i+2]] = &want{status: st[:1], old: tok[i+1], fromNameStat: true}
			i += 3
		} else {
			wants[tok[i+1]] = &want{status: st, fromNameStat: true}
			i += 2
		}
	}
	ns := strings.Split(git(t, dir, "diff", "--numstat", "-z", "-M", "HEAD"), "\x00")
	for i := 0; i < len(ns); i++ {
		f := strings.SplitN(ns[i], "\t", 3)
		if len(f) != 3 {
			continue
		}
		p := f[2]
		if p == "" {
			p = ns[i+2]
			i += 2
		}
		if w := wants[p]; w != nil {
			w.added, w.del, w.counted = f[0], f[1], true
		}
	}
	letter := map[Status]string{Added: "A", Modified: "M", Deleted: "D", Renamed: "R", Copied: "C", TypeChanged: "T", Unmerged: "U"}
	for p, w := range wants {
		r := rowOf(res, p)
		if r == nil {
			t.Errorf("git diff lists %q (%s); no row", p, w.status)
			continue
		}
		if letter[r.Status] != w.status || r.OldPath != w.old {
			t.Errorf("%q: row %v old %q; git %s old %q", p, r.Status, r.OldPath, w.status, w.old)
		}
		if w.counted {
			got := strconv.Itoa(r.Added) + " " + strconv.Itoa(r.Deleted)
			if r.Binary {
				got = "- -"
			}
			if got != w.added+" "+w.del {
				t.Errorf("%q: counts %s; git %s %s", p, got, w.added, w.del)
			}
		}
	}
	// Base ids against git ls-tree.
	baseIDs := map[string]string{}
	for _, e := range strings.Split(git(t, dir, "ls-tree", "-r", "-z", "HEAD"), "\x00") {
		head, p, ok := strings.Cut(e, "\t")
		if ok {
			baseIDs[p] = strings.Fields(head)[2]
		}
	}
	for _, r := range res.Rows {
		if r.Status == Untracked {
			continue
		}
		if _, ok := wants[r.Path]; !ok {
			t.Errorf("row %q (%v): git diff does not list it", r.Path, r.Status)
		}
		bp := r.Path
		if r.OldPath != "" {
			bp = r.OldPath
		}
		if r.BaseID != baseIDs[bp] {
			t.Errorf("%q: base id %q; ls-tree %q", r.Path, r.BaseID, baseIDs[bp])
		}
	}
	// Untracked files against git status -uall: each under exactly one
	// untracked row, and each folder row's count right.
	counts := map[string]int{}
	for _, e := range strings.Split(git(t, dir, "status", "--porcelain", "-z", "-uall"), "\x00") {
		p, ok := strings.CutPrefix(e, "?? ")
		if !ok {
			continue
		}
		var covers []string
		for _, r := range res.Rows {
			if r.Status == Untracked && (r.Path == p || r.IsDir() && strings.HasPrefix(p, r.Path)) {
				covers = append(covers, r.Path)
			}
		}
		if len(covers) != 1 {
			t.Errorf("untracked %q is under rows %q; want one", p, covers)
			continue
		}
		counts[covers[0]]++
	}
	for _, r := range res.Rows {
		if r.Status == Untracked && r.Files != counts[r.Path] {
			t.Errorf("%q: Files %d; git status -uall has %d", r.Path, r.Files, counts[r.Path])
		}
	}
	// Every path the script touched.
	for _, p := range touched {
		n := 0
		for _, r := range res.Rows {
			if r.Path == p || r.OldPath == p || r.IsDir() && strings.HasPrefix(p, r.Path) {
				n++
			}
		}
		if n != 1 {
			t.Errorf("touched %q is in %d rows; want 1", p, n)
		}
	}
	// Name rules ride every row.
	for _, r := range res.Rows {
		if strings.HasSuffix(r.Path, "_test.go") && r.Group.String() != "Tests" ||
			strings.HasSuffix(r.Path, ".md") && r.Group.String() != "Docs" {
			t.Errorf("%q: group %v", r.Path, r.Group)
		}
	}
}
