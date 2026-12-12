package changesettest

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	cs "github.com/somefunprojects/kaagaz/review/changeset"
)

// ops is the menu of edits. Each picks untouched paths, so that the status
// it expects is not disturbed by another edit in the same round.
var ops = []Op{
	{"modify-text", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 })
		if p == "" {
			return false
		}
		r.write(p, r.editText(r.Work[p].Data, 1+r.R.IntN(4)), r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"modify-crlf", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && uniformEOL(e.Data) == "\r\n" })
		if p == "" {
			return false
		}
		r.write(p, r.editText(r.Work[p].Data, 2), r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"modify-mixed-eol", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && bytetext.New(e.Data).EOLCounts().Mixed() })
		if p == "" {
			return false
		}
		r.write(p, r.editText(r.Work[p].Data, 2), r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"invalid-utf8", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 })
		if p == "" {
			return false
		}
		d := append([]byte("\xc3\x28 bad \xed\xa0\x80 utf8 \xff\n"), r.Work[p].Data...)
		r.write(p, d, r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"final-newline", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool {
			if !isText(e) || len(e.Data) < 2 {
				return false
			}
			ls := lines(e.Data)
			last := ls[len(ls)-1]
			return len(bytetext.TrimEOL(last)) > 0 && bytetext.LineEOL(last) != bytetext.CR
		})
		if p == "" {
			return false
		}
		d := r.Work[p].Data
		if l := lines(d); bytetext.LineEOL(l[len(l)-1]) == bytetext.NoEOL {
			d = append(bytes.Clone(d), eolOf(d)...)
		} else {
			d = d[:len(d)-bytetext.LineEOL(l[len(l)-1]).Len()]
		}
		r.write(p, d, r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"eol-convert", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool {
			u := uniformEOL(e.Data)
			return isText(e) && (u == "\n" || u == "\r\n")
		})
		if p == "" {
			return false
		}
		d := r.Work[p].Data
		if uniformEOL(d) == "\n" {
			d = bytes.ReplaceAll(d, []byte("\n"), []byte("\r\n"))
		} else {
			d = bytes.ReplaceAll(d, []byte("\r\n"), []byte("\n"))
		}
		r.write(p, d, r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindEOL, cs.Text)
		return true
	}},
	{"bom-flip", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 })
		if p == "" {
			return false
		}
		d := r.Work[p].Data
		if b, ok := bytes.CutPrefix(d, []byte(bytetext.UTF8BOM)); ok {
			d = b
		} else {
			d = append([]byte(bytetext.UTF8BOM), d...)
		}
		r.write(p, d, r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindBOM, cs.Text)
		return true
	}},
	{"add-text", func(r *Repo) bool {
		p := r.newPath("src", ".go")
		r.write(p, r.text(1, 30), cs.ModeFile)
		r.expect(cs.Added, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"add-empty", func(r *Repo) bool {
		p := r.newPath("src", ".txt")
		r.write(p, nil, cs.ModeFile)
		r.expect(cs.Added, p, "", cs.KindAdd, cs.Text)
		return true
	}},
	{"truncate", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 })
		if p == "" {
			return false
		}
		r.write(p, nil, r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"delete", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return e.Mode != cs.ModeGitlink && !strings.HasPrefix(p, "tree") })
		if p == "" {
			return false
		}
		r.remove(p)
		r.expect(cs.Deleted, p, "", cs.KindDelete, 0)
		return true
	}},
	{"rename-exact", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool {
			return e.Mode.IsRegular() && len(e.Data) > 0 && !strings.HasPrefix(p, "tree")
		})
		if p == "" || r.duplicated(p) {
			return false
		}
		e := r.Work[p]
		q := r.newPath("moved", path.Ext(p))
		r.remove(p)
		r.write(q, e.Data, e.Mode)
		r.expect(cs.Renamed, q, p, cs.KindRename, 0)
		return true
	}},
	{"rename-edit", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool {
			return isText(e) && len(lines(e.Data)) >= 12 && !strings.HasPrefix(p, "tree") && !r.resembled(p)
		})
		if p == "" {
			return false
		}
		e := r.Work[p]
		q := r.newPath("moved", path.Ext(p))
		r.remove(p)
		r.write(q, r.editText(e.Data, 1), e.Mode)
		r.expect(cs.Renamed, q, p, cs.KindHunk, cs.Text)
		return true
	}},
	{"copy-edit", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool {
			return isText(e) && len(lines(e.Data)) >= 12 && !strings.HasPrefix(p, "tree") && !r.resembled(p)
		})
		if p == "" {
			return false
		}
		e := r.Work[p]
		q := r.newPath("copied", path.Ext(p))
		r.write(q, r.editText(e.Data, 1), e.Mode)
		r.write(p, r.editText(e.Data, 1), e.Mode)
		r.expect(cs.Copied, q, p, cs.KindAdd, cs.Text)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"chmod", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return e.Mode.IsRegular() })
		if p == "" {
			return false
		}
		e := r.Work[p]
		m := cs.ModeExec
		if e.Mode == cs.ModeExec {
			m = cs.ModeFile
		}
		r.write(p, e.Data, m)
		r.expect(cs.ModeChanged, p, "", cs.KindMode, 0)
		return true
	}},
	{"modify-and-chmod", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 })
		if p == "" {
			return false
		}
		e := r.Work[p]
		m := cs.ModeExec
		if e.Mode == cs.ModeExec {
			m = cs.ModeFile
		}
		r.write(p, r.editText(e.Data, 1), m)
		r.expect(cs.Modified, p, "", cs.KindMode, cs.Text)
		return true
	}},
	{"add-symlink", func(r *Repo) bool {
		p := r.newPath("links", "")
		r.symlink(p, "../src/"+words[r.R.IntN(len(words))])
		r.expect(cs.Added, p, "", cs.KindAdd, cs.Symlink)
		return true
	}},
	{"retarget-symlink", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return e.Mode == cs.ModeSymlink })
		if p == "" {
			return false
		}
		r.symlink(p, string(r.Work[p].Data)+"-new")
		r.expect(cs.Modified, p, "", cs.KindReplace, cs.Symlink)
		return true
	}},
	{"file-to-symlink", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return e.Mode.IsRegular() && !strings.HasPrefix(p, "tree") })
		if p == "" {
			return false
		}
		r.symlink(p, "elsewhere")
		r.expect(cs.TypeChanged, p, "", cs.KindMode, cs.Symlink)
		return true
	}},
	{"symlink-to-file", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return e.Mode == cs.ModeSymlink })
		if p == "" {
			return false
		}
		r.write(p, r.text(1, 5), cs.ModeFile)
		r.expect(cs.TypeChanged, p, "", cs.KindMode, cs.Text)
		return true
	}},
	{"modify-binary", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool {
			return e.Mode.IsRegular() && bytes.IndexByte(e.Data, 0) >= 0 && len(e.Data) < HugeBytes
		})
		if p == "" {
			return false
		}
		d := bytes.Clone(r.Work[p].Data)
		d[r.R.IntN(len(d)-1)+1] ^= 0x5a
		r.write(p, d, r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindReplace, cs.Binary)
		return true
	}},
	{"add-binary", func(r *Repo) bool {
		p := r.newPath("data", ".bin")
		r.write(p, r.binary(), cs.ModeFile)
		r.expect(cs.Added, p, "", cs.KindAdd, cs.Binary)
		return true
	}},
	{"modify-huge", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return e.Mode.IsRegular() && len(e.Data) > HugeBytes })
		if p == "" {
			return false
		}
		r.write(p, append(append([]byte(nil), r.Work[p].Data...), "appended\n"...), r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindReplace, cs.Huge)
		return true
	}},
	{"add-huge", func(r *Repo) bool {
		p := r.newPath("data", ".txt")
		r.write(p, r.huge(), cs.ModeFile)
		r.expect(cs.Added, p, "", cs.KindAdd, cs.Huge)
		return true
	}},
	{"submodule-bump", func(r *Repo) bool {
		e, ok := r.Work["sub"]
		if r.linked || r.touched["sub"] || !ok || e.Mode != cs.ModeGitlink {
			return false
		}
		next := r.subB
		if string(e.Data) == r.subB {
			next = r.subA
		}
		gitCmd(r.T, r.abs("sub"), "checkout", "-q", next)
		r.Work["sub"] = cs.Entry{Mode: cs.ModeGitlink, Data: []byte(next)}
		r.touched["sub"] = true
		r.expect(cs.Modified, "sub", "", cs.KindReplace, cs.Submodule)
		return true
	}},
	{"add-nested-repo", func(r *Repo) bool {
		p := r.newPath("nested", "")
		dir := r.abs(p)
		initRepo(r.T, dir)
		os.WriteFile(filepath.Join(dir, "n.txt"), []byte("nested\n"), 0o644)
		id := commitAll(r.T, dir)
		r.Work[p] = cs.Entry{Mode: cs.ModeGitlink, Data: []byte(id)}
		r.touched[p] = true
		r.expect(cs.Added, p, "", cs.KindAdd, cs.Submodule)
		return true
	}},
	{"ignored", func(r *Repo) bool {
		// Files hidden by the tree's own, unchanged .gitignore: new in this
		// round, so they must be shown.
		r.serial++
		for _, p := range []string{"x" + itoa(r.serial) + ".log", "build/out" + itoa(r.serial) + ".o", "src/y" + itoa(r.serial) + ".log"} {
			full := r.abs(p)
			os.MkdirAll(filepath.Dir(full), 0o755)
			if err := os.WriteFile(full, []byte("ignored\n"), 0o644); err != nil {
				r.T.Fatal(err)
			}
			if strings.HasPrefix(p, "build/") {
				p = "build/"
			}
			r.ignore(p, false)
		}
		return true
	}},
	{"ignored-by-own-gitignore", func(r *Repo) bool {
		// A new .gitignore that hides itself and a source file next to it.
		dir := r.newPath("pkg", "")
		os.MkdirAll(r.abs(dir), 0o755)
		os.WriteFile(r.abs(dir+"/.gitignore"), []byte("*\n"), 0o644)
		os.WriteFile(r.abs(dir+"/z.go"), []byte("package z\n\nfunc init() { panic(\"hidden\") }\n"), 0o644)
		r.ignore(dir+"/", true) // git may list the directory or its two files
		return true
	}},
	{"ignored-by-info-exclude", func(r *Repo) bool {
		// A rule outside the tree, in .git/info/exclude.
		r.serial++
		name := "secret" + itoa(r.serial) + ".go"
		ex := strings.TrimSpace(r.Git("rev-parse", "--path-format=absolute", "--git-path", "info/exclude"))
		os.MkdirAll(filepath.Dir(ex), 0o755)
		f, err := os.OpenFile(ex, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			r.T.Fatal(err)
		}
		f.WriteString("/" + name + "\n")
		f.Close()
		os.WriteFile(r.abs(name), []byte("package main\n"), 0o644)
		// info/exclude is read for labels (ignore-rules-complete), so the
		// change set shows this file as ignored; it is shown either way
		// (gen_test accepts both for ignored paths).
		r.ignore(name, true)
		return true
	}},
	{"stage-edit", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 && r.inIndex(p) })
		if p == "" {
			return false
		}
		r.write(p, r.editText(r.Work[p].Data, 2), r.Work[p].Mode)
		r.Git("add", "--", p)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"stage-then-edit", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 && r.inIndex(p) })
		if p == "" {
			return false
		}
		r.write(p, r.editText(r.Work[p].Data, 2), r.Work[p].Mode)
		r.Git("add", "--", p)
		r.write(p, r.editText(r.Work[p].Data, 1), r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"intent-to-add", func(r *Repo) bool {
		p := r.newPath("src", ".go")
		r.write(p, r.text(2, 10), cs.ModeFile)
		r.Git("add", "-N", "--", p)
		r.expect(cs.Added, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"merge-conflict", func(r *Repo) bool {
		// Unmerged index entries (stages 1-3), conflict markers on disk.
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 && r.inIndex(p) })
		if p == "" {
			return false
		}
		e := r.Work[p]
		ours, theirs := r.editText(e.Data, 1), r.editText(e.Data, 1)
		var info strings.Builder
		for stage, b := range [][]byte{e.Data, ours, theirs} {
			id := strings.TrimSpace(gitIn(r.T, r.Dir, b, "hash-object", "-w", "--no-filters", "--stdin"))
			fmt.Fprintf(&info, "0 %s\t%s\n100644 %s %d\t%s\n", strings.Repeat("0", 40), p, id, stage+1, p)
		}
		gitIn(r.T, r.Dir, []byte(info.String()), "update-index", "--index-info")
		markers := slices.Concat([]byte("<<<<<<< ours\n"), ours, []byte("=======\n"), theirs, []byte(">>>>>>> theirs\n"))
		r.write(p, markers, e.Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"skip-worktree-edit", func(r *Repo) bool {
		// The index says "do not look"; the file on disk was edited anyway.
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 && r.inIndex(p) })
		if p == "" {
			return false
		}
		r.Git("update-index", "--skip-worktree", "--", p)
		r.flagged[p] = "skip"
		r.write(p, r.editText(r.Work[p].Data, 1), r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"assume-unchanged-edit", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 && r.inIndex(p) })
		if p == "" {
			return false
		}
		r.Git("update-index", "--assume-unchanged", "--", p)
		r.flagged[p] = "assume"
		r.write(p, r.editText(r.Work[p].Data, 1), r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"skip-worktree-absent", func(r *Repo) bool {
		// A sparse checkout leaves the file out: git treats it as
		// unchanged, but the file is not on disk, which is a change
		// outside git's view.
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && r.inIndex(p) })
		if p == "" {
			return false
		}
		r.Git("update-index", "--skip-worktree", "--", p)
		r.flagged[p] = "skip-absent"
		os.Remove(r.abs(p))
		r.pruneEmpty(p)
		r.touched[p] = true
		r.expect(cs.Deleted, p, "", cs.KindDelete, 0)
		r.Expect[len(r.Expect)-1].DiskOnly = true
		return true
	}},
	{"add-crlf-attr-file", func(r *Repo) bool {
		// "*.crlf text eol=crlf": stored LF, checked out CRLF. A file
		// written with CRLF is stored with LF; one line with a bare LF is
		// normalized away on commit and must be shown as a worktree change.
		stored := r.textStyle(3, 10, "lf")
		raw := crlf(stored)
		mixed := r.R.IntN(2) == 0
		if mixed {
			i := bytes.Index(raw, []byte("\r\n"))
			raw = slices.Concat(raw[:i], raw[i+1:])
		}
		p := r.newPath("eol", ".crlf")
		r.writeRaw(p, raw, stored, cs.ModeFile)
		r.expect(cs.Added, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"modify-crlf-attr-file", func(r *Repo) bool {
		p := r.pickFrom(func(p string, e cs.Entry) bool { return strings.HasSuffix(p, ".crlf") && e.Mode.IsRegular() })
		if p == "" {
			return false
		}
		r.write(p, r.editText(r.Work[p].Data, 2), r.Work[p].Mode)
		r.expect(cs.Modified, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"add-lf-attr-file-with-crlf", func(r *Repo) bool {
		// "*.lf text eol=lf" written with CRLF: stored LF, and the CRs on
		// disk are something git's checkout would never produce.
		stored := r.textStyle(2, 8, "lf")
		p := r.newPath("eol", ".lf")
		r.writeRaw(p, crlf(stored), stored, cs.ModeFile)
		r.expect(cs.Added, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"dirty-submodule", func(r *Repo) bool {
		if r.linked || r.touched["sub2"] {
			return false
		}
		os.WriteFile(filepath.Join(r.abs("sub2"), "dirty.txt"), []byte("uncommitted\n"), 0o644)
		r.subDirty = true
		r.touched["sub2"] = true
		r.expect(cs.WorktreeOnly, "sub2", "", cs.KindNested, 0)
		return true
	}},
	{"case-rename", func(r *Repo) bool {
		// A case-only rename made with git mv.
		p := r.pick(func(p string, e cs.Entry) bool {
			return isText(e) && len(e.Data) > 0 && strings.HasPrefix(p, "src/f") && strings.Count(p, "/") == 1 && r.inIndex(p)
		})
		if p == "" {
			return false
		}
		q := "src/F" + strings.TrimPrefix(p, "src/f")
		r.Git("mv", "--", p, q)
		r.Work[q] = r.Work[p]
		delete(r.Work, p)
		r.touched[p], r.touched[q] = true, true
		r.expect(cs.Renamed, q, p, cs.KindRename, 0)
		return true
	}},
	{"case-rename-on-disk", func(r *Repo) bool {
		// A case-only rename of the file alone. On a case-insensitive file
		// system git still finds it under its old name: the content is
		// unchanged, but the name on disk differs from what git records.
		p := r.pick(func(p string, e cs.Entry) bool {
			return isText(e) && len(e.Data) > 0 && strings.HasPrefix(p, "src/f") && strings.Count(p, "/") == 1 && r.inIndex(p)
		})
		if p == "" {
			return false
		}
		q := "src/F" + strings.TrimPrefix(p, "src/f")
		if err := os.Rename(r.abs(p), r.abs(q)); err != nil {
			r.T.Fatal(err)
		}
		r.diskRename(p, q)
		return true
	}},
	{"nfd-rename-on-disk", func(r *Repo) bool {
		// The same name in another Unicode normalization (NFC to NFD).
		var p string
		for i := range 4 {
			c := fmt.Sprintf("nfc/caf\u00e9%d.txt", i)
			if e, ok := r.Work[c]; ok && !r.touched[c] && e.Mode.IsRegular() && r.inIndex(c) {
				p = c
				break
			}
		}
		if p == "" {
			return false
		}
		q := strings.Replace(p, "\u00e9", "e\u0301", 1)
		if err := os.Rename(r.abs(p), r.abs(q)); err != nil {
			r.T.Fatal(err)
		}
		r.diskRename(p, q)
		return true
	}},
	{"modify-tracked-ignored", func(r *Repo) bool {
		e, ok := r.Work["keep.log"]
		if r.touched["keep.log"] || !ok {
			return false
		}
		r.write("keep.log", append(bytes.Clone(e.Data), "more\n"...), e.Mode)
		r.expect(cs.Modified, "keep.log", "", cs.KindHunk, cs.Text)
		return true
	}},
	{"awkward-name", func(r *Repo) bool {
		r.serial++
		names := []string{"sp ace %d.txt", "tab\there%d.txt", "new\nline%d.txt", "quote\"%d'.txt",
			"back\\slash%d.txt", "-dash%d.txt", "ünï cödé %d.txt", "emoji 🎉%d.txt", "zero​width%d.txt"}
		p := "odd/" + strings.ReplaceAll(names[r.R.IntN(len(names))], "%d", itoa(r.serial))
		r.write(p, r.text(1, 5), cs.ModeFile)
		r.expect(cs.Added, p, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"file-to-dir", func(r *Repo) bool {
		p := r.pick(func(p string, e cs.Entry) bool { return isText(e) && len(e.Data) > 0 && !strings.HasPrefix(p, "tree") })
		if p == "" {
			return false
		}
		r.remove(p)
		q := p + "/inner.txt"
		r.write(q, r.text(1, 5), cs.ModeFile)
		r.expect(cs.Deleted, p, "", cs.KindDelete, 0)
		r.expect(cs.Added, q, "", cs.KindHunk, cs.Text)
		return true
	}},
	{"dir-to-symlink", func(r *Repo) bool {
		// Replace a directory of tracked files by a symlink to another
		// directory: the files below it are gone, as for git, even though
		// opening them through the symlink would succeed.
		var dir string
		for i := range 6 {
			d := "tree" + itoa(i)
			if _, ok := r.Work[d]; !ok && !r.touched[d] && r.dirFiles(d) != nil {
				dir = d
				break
			}
		}
		if dir == "" {
			return false
		}
		for _, p := range r.dirFiles(dir) {
			r.remove(p)
			r.expect(cs.Deleted, p, "", cs.KindDelete, 0)
		}
		if err := os.RemoveAll(r.abs(dir)); err != nil {
			r.T.Fatal(err)
		}
		decoy := r.newPath("decoy", "")
		r.write(decoy+"/a.txt", r.text(1, 4), cs.ModeFile)
		r.expect(cs.Added, decoy+"/a.txt", "", cs.KindHunk, cs.Text)
		r.symlink(dir, decoy)
		r.expect(cs.Added, dir, "", cs.KindAdd, cs.Symlink)
		return true
	}},
	{"unreadable-file", func(r *Repo) bool {
		var p string
		if r.R.IntN(2) == 0 {
			p = r.pick(func(p string, e cs.Entry) bool { return e.Mode.IsRegular() && !strings.HasPrefix(p, "tree") })
		}
		if p == "" {
			p = r.newPath("secret", ".txt")
			r.write(p, r.text(1, 4), cs.ModeFile)
		}
		if err := os.Chmod(r.abs(p), 0); err != nil {
			r.T.Fatal(err)
		}
		r.Unreadable[p] = true
		r.touched[p] = true
		r.expect(cs.Unreadable, p, "", cs.KindUnreadable, 0)
		return true
	}},
	{"unreadable-dir", func(r *Repo) bool {
		dir := r.newPath("locked", "")
		r.write(dir+"/inside.txt", r.text(1, 4), cs.ModeFile)
		if err := os.Chmod(r.abs(dir), 0); err != nil {
			r.T.Fatal(err)
		}
		r.Unreadable[dir+"/"] = true
		r.expect(cs.Unreadable, dir+"/", "", cs.KindUnreadable, 0)
		return true
	}},
}

// diskRename records a rename made on disk only, from p to q, which differ
// only in case or normalization. Where the file system folds the
// difference, git still finds the file as p: unchanged, with a name change
// shown. Elsewhere p is gone and q is a new file: a rename.
func (r *Repo) diskRename(p, q string) {
	folds := r.CaseInsensitive
	if !strings.EqualFold(p, q) {
		folds = r.NormInsensitive
	}
	r.touched[p], r.touched[q] = true, true
	if folds {
		r.renamedOnDisk[q] = p
		r.expect(cs.Renamed, q, p, cs.KindRename, 0)
		r.Expect[len(r.Expect)-1].DiskOnly = true
		return
	}
	r.Work[q] = r.Work[p]
	delete(r.Work, p)
	r.expect(cs.Renamed, q, p, cs.KindRename, 0)
}

// gitIn runs git with stdin.
func gitIn(t testing.TB, dir string, stdin []byte, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}

// dirFiles returns the model paths below dir, or nil.
func (r *Repo) dirFiles(dir string) []string {
	var out []string
	for p := range r.Work {
		if strings.HasPrefix(p, dir+"/") {
			if r.touched[p] {
				return nil
			}
			out = append(out, p)
		}
	}
	return out
}

// resembled reports whether another file of the model shares a third of p's
// lines, so that a rename or copy of p could legitimately pair with it
// instead (a copy made in an earlier round, say).
func (r *Repo) resembled(p string) bool {
	mine := map[string]bool{}
	ls := lines(r.Work[p].Data)
	for _, l := range ls {
		mine[string(l)] = true
	}
	for q, e := range r.Work {
		if q == p || !isText(e) {
			continue
		}
		n := 0
		for _, l := range lines(e.Data) {
			if mine[string(l)] && len(bytetext.TrimEOL(l)) > 0 {
				n++
			}
		}
		if n*3 >= len(ls) {
			return true
		}
	}
	return false
}

// duplicated reports whether another file of the model has p's content, so
// that an exact rename of p could legitimately pair with it instead.
func (r *Repo) duplicated(p string) bool {
	for q, e := range r.Work {
		if q != p && e.Mode.IsRegular() && bytes.Equal(e.Data, r.Work[p].Data) {
			return true
		}
	}
	return false
}

// uniformEOL returns the terminator of data if all its lines but an
// unterminated last one use the same one, and "" otherwise.
func uniformEOL(data []byte) string {
	c := bytetext.New(data).EOLCounts()
	switch {
	case c.Mixed() || c.CR > 0:
		return ""
	case c.LF > 0:
		return "\n"
	case c.CRLF > 0:
		return "\r\n"
	}
	return ""
}

func itoa(n int) string {
	var b [20]byte
	i := len(b)
	for {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
		if n == 0 {
			return string(b[i:])
		}
	}
}
