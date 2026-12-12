package changeset_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

func TestZZNFDBaseReview2ContentModeSymlinkCRLF(t *testing.T) {
	t.Run("content_changed_real_hunk_and_moved", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n\nfunc F() int {\n\treturn 1\n}\n"})
		f.toNFC(nfdName, "package a\n\nfunc F() int {\n\treturn 2\n}\n")
		cs := f.load()
		wantRows(t, cs, "modified "+nfdName)
		fc := fileAt(cs, nfdName)
		if fc == nil || len(fc.Changes) != 1 || fc.Changes[0].Kind != changeset.KindHunk {
			t.Fatalf("changes = %+v, want one KindHunk on %q", fc, nfdName)
		}
		if len(fc.Changes[0].Hunks) == 0 || !strings.Contains(string(fc.New.Data), "return 2") || !strings.Contains(string(fc.Old.Data), "return 1") {
			t.Fatalf("unexpected diff hunk/data: old=%q new=%q hunks=%v", fc.Old.Data, fc.New.Data, fc.Changes[0].Hunks)
		}
		if _, ok := cs.TargetSum(nfdName); !ok {
			t.Fatalf("TargetSum(%q) missing", nfdName)
		}
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})

	t.Run("unstaged_chmod_filemode_true", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.git("config", "core.fileMode", "true")
		f.toNFC(nfdName, "package a\n")
		if err := os.Chmod(f.abs(nfcName), 0o755); err != nil {
			t.Fatal(err)
		}
		cs := f.load()
		wantRows(t, cs, "mode-only "+nfdName)
		fc := fileAt(cs, nfdName)
		if fc == nil || fc.New.Mode != changeset.ModeExec {
			t.Fatalf("mode = %+v, want ModeExec", fc)
		}
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})

	t.Run("staged_chmod_on_twin_kept_added", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.toNFC(nfdName, "package a\n")
		f.git("config", "core.fileMode", "false")
		f.git("add", nfcName)
		f.git("update-index", "--chmod=+x", nfcName)
		cs := f.load()
		wantRows(t, cs, "added "+nfcName)
		if fc := fileAt(cs, nfcName); fc == nil || fc.New.Mode != changeset.ModeExec {
			t.Fatalf("staged mode = %+v, want ModeExec", fc)
		}
	})

	t.Run("symlink_target_changed", func(t *testing.T) {
		f := nfdBase(t, nil)
		if err := os.Symlink("a.go", f.abs("linke\u0301")); err != nil {
			t.Fatal(err)
		}
		f.commit()
		f.remove("linke\u0301")
		if err := os.Symlink("b.go", f.abs("link\u00e9")); err != nil {
			t.Fatal(err)
		}
		f.git("config", "core.precomposeunicode", "true")
		cs := f.load()
		wantRows(t, cs, "modified linke\u0301")
		fc := fileAt(cs, "linke\u0301")
		if fc == nil || string(fc.Old.Data) != "a.go" || string(fc.New.Data) != "b.go" {
			t.Fatalf("symlink data = old %q new %q, want a.go -> b.go", fc.Old.Data, fc.New.Data)
		}
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})

	t.Run("type_changed_file_to_symlink_unstaged", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.remove(nfdName)
		if err := os.Symlink("a.go", f.abs(nfcName)); err != nil {
			t.Fatal(err)
		}
		f.git("config", "core.precomposeunicode", "true")
		cs := f.load()
		wantRows(t, cs, "type-changed "+nfdName)
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})

	t.Run("type_changed_symlink_to_file_unstaged", func(t *testing.T) {
		f := nfdBase(t, nil)
		if err := os.Symlink("a.go", f.abs("linke\u0301")); err != nil {
			t.Fatal(err)
		}
		f.commit()
		f.remove("linke\u0301")
		f.write("link\u00e9", "package a\n")
		f.git("config", "core.precomposeunicode", "true")
		cs := f.load()
		wantRows(t, cs, "type-changed linke\u0301")
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})

	t.Run("crlf_gitattributes_unchanged_and_edited", func(t *testing.T) {
		f := nfdBase(t, map[string]string{
			".gitattributes": "*.go text\n",
			nfdName:          "package a\n\nvar x = 1\n",
		})
		f.toNFC(nfdName, "package a\r\n\r\nvar x = 1\r\n")
		cs := f.load()
		wantRows(t, cs)
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}

		f.write(nfcName, "package a\r\n\r\nvar x = 1\r\nvar y = 2\r\n")
		cs = f.load()
		wantRows(t, cs, "modified "+nfdName)
		fc := fileAt(cs, nfdName)
		if fc == nil || len(fc.Changes) != 1 || fc.Changes[0].Kind != changeset.KindHunk {
			t.Fatalf("changes = %+v, want one KindHunk (lineEnds cleaned)", fc)
		}
		if len(fc.Changes[0].Hunks) != 1 || len(fc.Changes[0].Hunks[0].Old) != 0 || string(fc.Changes[0].Hunks[0].New) != "var y = 2\n" {
			t.Fatalf("expected single added line hunk after CRLF cleaning, got %+v", fc.Changes[0].Hunks)
		}
	})
}

func TestZZNFDBaseReview2MaxNewFilesAndTwoPassLoad(t *testing.T) {
	t.Run("max_new_files_counts_only_after_twins_dropped", func(t *testing.T) {
		f := nfdBase(t, map[string]string{
			"cafe\u03011.go": "package a\n",
			"cafe\u03012.go": "package a\n",
		})
		f.toNFC("cafe\u03011.go", "package a\n")
		f.toNFC("cafe\u03012.go", "package a\n")
		f.write("new.go", "package new\n")
		f.opts.MaxNewFiles = 1
		cs := f.load()
		wantRows(t, cs, "added new.go")
		if len(cs.Warnings) != 0 {
			t.Fatalf("unexpected warnings (MaxNewFiles counted dropped twins?): %q", cs.Warnings)
		}
	})

	t.Run("two_pass_load_with_unchanged_and_modified_twin", func(t *testing.T) {
		const modNFD, modNFC = "mode\u0301.go", "mod\u00e9.go"
		f := nfdBase(t, map[string]string{
			nfdName:    "package a\n",
			modNFD:     "package m\n",
			"other.go": "package o\n",
		})
		f.toNFC(nfdName, "package a\n")
		f.toNFC(modNFD, "package m\nvar z = 1\n")
		f.write("other.go", "package o\nvar init = 1\n")
		f.git("config", "core.precomposeunicode", "true")

		cs, g := relistNewLoad(t, f, func() {
			f.write("other.go", "package o\nvar late = 1\n")
		})
		if g.lists < 2 || cs.Torn {
			t.Fatalf("lists=%d torn=%v warnings=%q rows=%q", g.lists, cs.Torn, cs.Warnings, rows(cs))
		}
		wantRows(t, cs, "modified "+modNFD, "modified other.go")
	})

	t.Run("two_pass_load_modified_twin_written_at_list_settles", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.toNFC(nfdName, "package a\nvar x = 1\n")

		cs, g := relistNewLoad(t, f, func() {
			// Touch nfcName right after first List before readListed runs, or let writtenSince see it.
			f.write(nfcName, "package a\nvar x = 2\n")
		})
		if g.lists < 2 || cs.Torn {
			t.Fatalf("lists=%d torn=%v warnings=%q rows=%q", g.lists, cs.Torn, cs.Warnings, rows(cs))
		}
		wantRows(t, cs, "modified "+nfdName)
	})
}

func TestZZNFDBaseReview2MixedFormsAndParentFolder(t *testing.T) {
	t.Run("mixed_base_folder_nfd_file_nfc", func(t *testing.T) {
		f := nfdBase(t, map[string]string{"cafe\u0301/b\u00e9.go": "package x\n"})
		f.remove("cafe\u0301")
		f.write("caf\u00e9/b\u00e9.go", "package x\n")
		f.git("config", "core.precomposeunicode", "true")
		first := rows(f.load())
		wantRows(t, f.load(), "added caf\u00e9/b\u00e9.go")
		for i := range 10 {
			if got := rows(f.load()); !slices.Equal(got, first) {
				t.Fatalf("load %d: %q != %q", i, got, first)
			}
		}
	})

	t.Run("mixed_base_folder_nfc_file_nfd", func(t *testing.T) {
		f := nfdBase(t, map[string]string{"caf\u00e9/be\u0301.go": "package x\n"})
		f.remove("caf\u00e9")
		f.write("caf\u00e9/b\u00e9.go", "package x\n")
		f.git("config", "core.precomposeunicode", "true")
		first := rows(f.load())
		wantRows(t, f.load(), "added caf\u00e9/b\u00e9.go")
		for i := range 10 {
			if got := rows(f.load()); !slices.Equal(got, first) {
				t.Fatalf("load %d: %q != %q", i, got, first)
			}
		}
	})

	t.Run("neither_nfc_nor_nfd_in_base", func(t *testing.T) {
		const third = "\u00e2\u0323.go"
		const nfc3 = "\u1ead.go"
		f := nfdBase(t, map[string]string{third: "package x\n"})
		f.remove(third)
		f.write(nfc3, "package x\n")
		f.git("config", "core.precomposeunicode", "true")
		first := rows(f.load())
		wantRows(t, f.load(), "added "+nfc3)
		for i := range 10 {
			if got := rows(f.load()); !slices.Equal(got, first) {
				t.Fatalf("load %d: %q != %q", i, got, first)
			}
		}
	})

	t.Run("parent_folder_nfd_ascii_leaf", func(t *testing.T) {
		f := nfdBase(t, map[string]string{"cafe\u0301/leaf.go": "package x\n"})
		f.toNFC("cafe\u0301/leaf.go", "package x\n")
		cs := f.load()
		wantRows(t, cs)
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})
}

func TestZZNFDBaseReview2SameObjectEdgeCases(t *testing.T) {
	t.Run("file_replaced_by_dir_with_file", func(t *testing.T) {
		f := nfdBase(t, map[string]string{"cafe\u0301": "content\n"})
		f.remove("cafe\u0301")
		f.write("caf\u00e9/sub.go", "package sub\n")
		f.git("config", "core.precomposeunicode", "true")
		cs := f.load()
		wantRows(t, cs, "deleted cafe\u0301", "added caf\u00e9/sub.go")
	})

	t.Run("file_replaced_by_empty_dir", func(t *testing.T) {
		f := nfdBase(t, map[string]string{"cafe\u0301": "content\n"})
		f.remove("cafe\u0301")
		if err := os.Mkdir(f.abs("caf\u00e9"), 0o755); err != nil {
			t.Fatal(err)
		}
		f.git("config", "core.precomposeunicode", "true")
		cs := f.load()
		wantRows(t, cs, "deleted cafe\u0301")
	})

	t.Run("deleted_between_list_and_stat", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.toNFC(nfdName, "package a\n")
		f.opts.MaxScans = 1
		g := &countGit{GitList: gitsource.Git, after: func() {
			f.remove(nfcName)
		}}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		o := f.opts
		o.BaseBlobs, o.Git = gitguard.Blobs, g
		cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
		if err != nil {
			t.Fatal(err)
		}
		if !cs.Torn {
			t.Fatalf("expected Torn when %s deleted between list and stat; got rows=%q", nfcName, rows(cs))
		}
		if fc := fileAt(cs, nfcName); fc == nil || fc.Status != changeset.Unreadable {
			t.Fatalf("expected Unreadable row for %s, got %+v (rows %q)", nfcName, fc, rows(cs))
		}
	})

	t.Run("intent_to_add_unchanged_dropped", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.toNFC(nfdName, "package a\n")
		f.git("add", "-N", nfcName)
		cs := f.load()
		wantRows(t, cs)
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})

	t.Run("intent_to_add_mode_differs_kept", func(t *testing.T) {
		f := nfdBase(t, nil)
		f.writeMode(nfdName, "package a\n", 0o755)
		f.commit()
		f.git("config", "core.fileMode", "true")
		f.remove(nfdName)
		f.writeMode(nfcName, "package a\n", 0o644)
		f.git("config", "core.precomposeunicode", "true")
		f.git("add", "-N", nfcName)
		cs := f.load()
		wantRows(t, cs, "added "+nfcName, "mode-only "+nfdName)
	})

	t.Run("staged_then_deleted_on_disk", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.toNFC(nfdName, "package a\n")
		f.git("add", nfcName)
		f.remove(nfcName)
		cs := f.load()
		wantRows(t, cs, "deleted "+nfdName)
	})

	t.Run("unmerged_conflict_twin", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\nline1\n"})
		baseBlob := strings.TrimSpace(f.git("rev-parse", "HEAD:"+nfdName))
		f.toNFC(nfdName, "package a\n<<<<<<< HEAD\nmain\n=======\nside\n>>>>>>> side\n")
		workBlob := strings.TrimSpace(f.git("hash-object", "-w", nfcName))
		// Stage unmerged stage 1 & 2 under NFD base name and stage 3 under NFC twin.
		cmd := f.gitCmd("-c", "core.precomposeunicode=false", "update-index", "--index-info")
		cmd.Stdin = strings.NewReader(fmt.Sprintf("0 0000000000000000000000000000000000000000 0\t%s\n100644 %s 1\t%s\n100644 %s 2\t%s\n100644 %s 3\t%s\n",
			nfdName, baseBlob, nfdName, workBlob, nfdName, workBlob, nfcName))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("update-index: %v\n%s", err, out)
		}
		cs := f.load()
		wantRows(t, cs, "modified "+nfdName)
	})

	t.Run("fifo_replaces_nfd_base_file", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.git("-c", "core.precomposeunicode=false", "rm", "--cached", "-q", nfdName)
		f.remove(nfdName)
		if err := syscall.Mkfifo(f.abs(nfcName), 0o644); err != nil {
			t.Skip("mkfifo:", err)
		}
		f.git("config", "core.precomposeunicode", "true")
		cs := f.load()
		// git ls-files --others does not list untracked FIFOs; base file shows deleted, no crash or wrong drop.
		wantRows(t, cs, "deleted "+nfdName)
	})

	t.Run("submodule_nfd_path", func(t *testing.T) {
		sub := nfdBase(t, map[string]string{"a.go": "package sub\n"})
		f := nfdBase(t, nil)
		f.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", sub.dir, "sube\u0301")
		f.commit()
		f.git("config", "core.precomposeunicode", "true")
		cs := f.load()
		wantRows(t, cs, "worktree-only sub\u00e9/")
		// Remove submodule from outer index leaving files on disk without .git:
		f.git("-c", "core.precomposeunicode=false", "rm", "--cached", "-q", "sube\u0301")
		f.remove("sube\u0301/.git")
		f.move("sube\u0301", "sub\u00e9")
		cs2 := f.load()
		wantRows(t, cs2, "deleted sube\u0301/")
	})
}

func (f *walkFix) gitCmd(args ...string) *exec.Cmd {
	cmd := testgit.Command(f.dir, args...)
	cmd.Env = testgit.Env("GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	return cmd
}

func TestZZNFDBaseReview2HardLinks(t *testing.T) {
	t.Run("two_untracked_links_keep_added_stable", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.toNFC(nfdName, "package a\n")
		if err := os.Link(f.abs(nfcName), f.abs("hard.go")); err != nil {
			t.Skip("hard links not made here: ", err)
		}
		first := rows(f.load())
		wantRows(t, f.load(), "added "+nfcName, "added hard.go")
		for i := range 10 {
			if got := rows(f.load()); !slices.Equal(got, first) {
				t.Fatalf("load %d: %q != %q", i, got, first)
			}
		}
	})

	t.Run("base_file_hardlinked_to_ignored_keeps_added", func(t *testing.T) {
		f := nfdBase(t, map[string]string{
			".gitignore": "ignored.go\n",
			nfdName:      "package a\n",
		})
		f.toNFC(nfdName, "package a\n")
		if err := os.Link(f.abs(nfcName), f.abs("ignored.go")); err != nil {
			t.Skip("hard links not made here: ", err)
		}
		wantRows(t, f.load(), "added "+nfcName)
	})
}

func TestZZNFDBaseReview2TwoListedAndStagedRename(t *testing.T) {
	t.Run("staged_nfc_and_modified_nfd_both_listed", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.toNFC(nfdName, "package a\nvar v = 2\n")
		f.git("add", nfcName)
		cs := f.load()
		wantRows(t, cs, "modified "+nfdName)
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})

	t.Run("git_mv_nfd_to_nfc_wm_holds_nfc", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.git("config", "core.precomposeunicode", "true")
		f.git("-c", "core.precomposeunicode=false", "mv", "-f", nfdName, nfcName)
		cs := f.load()
		wantRows(t, cs, "renamed "+nfdName+" -> "+nfcName+" 100%")
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})

	t.Run("git_rm_cached_nfd_and_untracked_nfc", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.git("rm", "--cached", "-q", nfdName)
		f.toNFC(nfdName, "package a\n")
		cs := f.load()
		wantRows(t, cs, "renamed "+nfdName+" -> "+nfcName+" 100%")
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})

	t.Run("staged_nfc_in_index_nfd_in_worktree", func(t *testing.T) {
		f := nfdBase(t, map[string]string{nfdName: "package a\n"})
		f.write(nfdName, "package a\nvar v = 2\n")
		blob := strings.TrimSpace(f.git("hash-object", "-w", nfcName))
		f.git("update-index", "--add", "--cacheinfo", "100644,"+blob+","+nfcName)
		cs := f.load()
		wantRows(t, cs, "modified "+nfdName)
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})

	t.Run("staged_rename_from_other_into_twin", func(t *testing.T) {
		f := nfdBase(t, map[string]string{
			nfdName:    "package a\n",
			"other.go": "package a\n",
		})
		f.toNFC(nfdName, "package a\n")
		f.git("rm", "-q", "other.go")
		f.git("add", nfcName)
		cs := f.load()
		wantRows(t, cs, "deleted other.go")
		if m := f.moved(cs); m != "" {
			t.Fatalf("at rest, Moved names %q", m)
		}
	})
}

func TestZZNFDBaseReview2PrecomposeFalseOnMac(t *testing.T) {
	f := nfdBase(t, map[string]string{nfdName: "package a\n"})
	// core.precomposeunicode stays false; disk holds NFD bytes.
	cs := f.load()
	wantRows(t, cs)

	f.write(nfdName, "package a\nvar edit = 1\n")
	cs = f.load()
	wantRows(t, cs, "modified "+nfdName)

	// Verify git status lists NFD name when precomposeunicode is false.
	if out := f.git("-c", "core.quotepath=false", "status", "--porcelain"); !strings.Contains(out, nfdName) {
		t.Fatalf("expected git status to list NFD bytes %q, got %q", nfdName, out)
	}
}

func TestZZNFDBaseReview2ManyNonASCIICost(t *testing.T) {
	f := nfdBase(t, nil)
	f.git("config", "core.precomposeunicode", "true")
	var want []string
	for i := range 1000 {
		p := fmt.Sprintf("ascii_%04d.go", i)
		f.write(p, "package a\n")
		want = append(want, "added "+p)
		q := fmt.Sprintf("caf\u00e9_%04d.go", i)
		f.write(q, "package a\n")
		want = append(want, "added "+q)
	}
	start := time.Now()
	cs := f.load()
	t.Logf("loading 2000 files (1000 non-ASCII) took %v", time.Since(start))
	if len(cs.Files) != len(want) {
		t.Fatalf("got %d rows, want %d", len(cs.Files), len(want))
	}
	if dir := filepath.Dir(f.dir); dir == "" {
		t.Fatal("empty dir")
	}
}
