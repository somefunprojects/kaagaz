package changeset_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// BIG (added by t3/nfd-base-not-added, fromgit.go:658-675):
// When a base committed on Linux holds two NFD names differing only in case
// (cafe\u0301.go and Cafe\u0301.go) and the disk holds caf\u00e9.go, recased folds
// both into one map entry fold["caf\u00e9.go"] in random Go map order. When
// Cafe\u0301.go wins the slot, norm.NFC.String("Cafe\u0301.go") != norm.NFC.String("caf\u00e9.go")
// so recased deletes Cafe\u0301.go from w.m.Entries and keeps caf\u00e9.go as added
// instead of dropping it as a twin of cafe\u0301.go. Loads of the same untouched
// tree flip non-deterministically between ["modified Cafe\u0301.go"] and
// ["deleted Cafe\u0301.go", "added caf\u00e9.go"].
func TestZZNFDBaseReviewTwoNFDCaseVariantsNonDeterministic(t *testing.T) {
	f := nfdBase(t, map[string]string{
		"cafe\u0301.go": "package lower\n",
	})
	caseFolds(t, f)
	f.write("tmp.go", "package upper\n")
	f.commit()
	upperBlob := strings.TrimSpace(f.git("rev-parse", "HEAD:tmp.go"))
	f.git("update-index", "--add", "--cacheinfo", "100644,"+upperBlob+",Cafe\u0301.go")
	f.git("commit", "-q", "-m", "both cases NFD")
	f.toNFC("cafe\u0301.go", "package lower\n")

	want := []string{"modified Cafe\u0301.go"}
	for i := range 60 {
		cs := f.load()
		got := rows(cs)
		if !slices.Equal(got, want) {
			t.Fatalf("run %d: person sees %q (non-deterministic fold collision between cafe\\u0301.go and Cafe\\u0301.go); should see %q every run", i, got, want)
		}
	}
}

// BIG (added by t3/nfd-base-not-added, fromgit.go:652-667):
// key(p) applies norm.NFC.String then strings.ToLower. For NFD "I\u0307.go",
// norm.NFC composes it to "\u0130.go" (Turkish dotted capital I), and
// strings.ToLower("\u0130.go") drops the combining dot to bare "i.go". When a
// base holds both i.go and I\u0307.go (distinct files on both Linux and macOS
// APFS), they collide under fold["i.go"] in random map order, breaking a plain
// ASCII case-only rename i.go -> I.go about half the time.
func TestZZNFDBaseReviewTurkishIDotBreaksASCIIRename(t *testing.T) {
	f := nfdBase(t, map[string]string{
		"i.go":       "package i\n",
		"I\u0307.go": "package idot\n",
	})
	caseFolds(t, f)
	f.git("config", "core.precomposeunicode", "true")
	f.move("i.go", "I.go")

	for i := range 60 {
		cs := f.load()
		fc := fileAt(cs, "I.go")
		if fc == nil || fc.Status != changeset.Renamed || fc.OldPath != "i.go" {
			t.Fatalf("run %d: person sees %q for ASCII case-only rename i.go -> I.go (I\\u0307.go collided with i.go under strings.ToLower(norm.NFC)); should see renamed i.go -> I.go", i, rows(cs))
		}
	}
}

// BIG (added by t3/nfd-base-not-added, fromgit.go:652-667):
// On APFS, I\u0307.go and i\u0307.go fold to the same object on disk. On editor,
// strings.ToLower("I\u0307.go") was "i\u0307.go", so the case-only rename
// I\u0307.go -> i\u0307.go paired as Renamed. With norm.NFC first, key("I\u0307.go")
// becomes "i.go" while key("i\u0307.go") stays "i\u0307.go", so recased misses
// the match and shows the rename as an Added file.
func TestZZNFDBaseReviewTurkishIDotCaseOnlyRename(t *testing.T) {
	f := nfdBase(t, map[string]string{"I\u0307.go": "package a\n"})
	caseFolds(t, f)
	f.git("config", "core.precomposeunicode", "true")
	f.move("I\u0307.go", "i\u0307.go")

	cs := f.load()
	fc := fileAt(cs, "i\u0307.go")
	if fc == nil || fc.Status != changeset.Renamed || fc.OldPath != "I\u0307.go" {
		t.Fatalf("person sees %q for case-only rename I\\u0307.go -> i\\u0307.go; should see renamed I\\u0307.go -> i\\u0307.go", rows(cs))
	}
}

// BIG (pre-existing on editor, incomplete against the 2026-12-12 ruling;
// fromgit.go:644,653,670-675):
// Renaming NFD base file cafe\u0301.go to Caf\u00e9.go (other case AND other
// Unicode form) shows Renamed while unstaged, but once staged (`git add Caf\u00e9.go`
// or `git add -A`) Caf\u00e9.go is in read rather than newFiles, so folds is false
// and the rename branch (`else if i < len(newFiles)`) never runs. The person
// sees "added Caf\u00e9.go" instead of a rename.
func TestZZNFDBaseReviewStagedCaseAndFormRename(t *testing.T) {
	f := nfdBase(t, map[string]string{nfdName: "package a\n"})
	caseFolds(t, f)
	f.remove(nfdName)
	f.write("Caf\u00e9.go", "package a\n")
	f.git("config", "core.precomposeunicode", "true")
	f.git("add", "Caf\u00e9.go")

	cs := f.load()
	fc := fileAt(cs, "Caf\u00e9.go")
	if len(cs.Files) != 1 || fc == nil || fc.Status != changeset.Renamed || fc.OldPath != nfdName {
		t.Fatalf("person sees %q after staging case+form rename %s -> Caf\u00e9.go; should see one renamed row %s -> Caf\u00e9.go", rows(cs), nfdName, nfdName)
	}
}

// BIG (pre-existing on editor, incomplete against the 2026-12-12 ruling;
// fromgit.go:644,653,670-675):
// Same staged case+form rename with a content edit: the person sees TWO rows
// for one file ("added Caf\u00e9.go" AND "modified cafe\u0301.go") instead of one
// rename row.
func TestZZNFDBaseReviewStagedCaseAndFormRenameEdited(t *testing.T) {
	f := nfdBase(t, map[string]string{nfdName: "package a\nfunc F() {}\n"})
	caseFolds(t, f)
	f.remove(nfdName)
	f.write("Caf\u00e9.go", "package a\nfunc F() {}\nfunc G() {}\n")
	f.git("config", "core.precomposeunicode", "true")
	f.git("add", "Caf\u00e9.go")

	cs := f.load()
	fc := fileAt(cs, "Caf\u00e9.go")
	if len(cs.Files) != 1 || fc == nil || fc.Status != changeset.Renamed || fc.OldPath != nfdName {
		t.Fatalf("person sees %q after staging edited case+form rename %s -> Caf\u00e9.go; should see one renamed row %s -> Caf\u00e9.go", rows(cs), nfdName, nfdName)
	}
}

// SMALL (added by t3/nfd-base-not-added, fromgit.go:455-459):
// With core.fileMode=false, staging +x on the composed name via
// `git add caf\u00e9.go && git update-index --chmod=+x caf\u00e9.go` records
// modes["caf\u00e9.go"] = 0100755 while cafe\u0301.go stays unlisted; recased
// drops caf\u00e9.go and deletes modes["caf\u00e9.go"], so the staged mode change
// disappears completely.
func TestZZNFDBaseReviewStagedChmodFileModeFalseDropped(t *testing.T) {
	f := nfdBase(t, map[string]string{nfdName: "package a\n"})
	f.toNFC(nfdName, "package a\n")
	f.git("config", "core.fileMode", "false")
	f.git("add", nfcName)
	f.git("update-index", "--chmod=+x", nfcName)

	cs := f.load()
	if len(cs.Files) == 0 {
		t.Fatalf("person sees no rows (%q) after staging --chmod=+x on %s with core.fileMode=false; staged executable bit change was silently dropped", rows(cs), nfcName)
	}
}

// SMALL (pre-existing on editor, incomplete for NFD directories;
// fromgit.go:376-386):
// An unchanged NFD-named base directory whose file count exceeds ExamineFiles
// (or ExamineBytes) hits the WorkFolder cut-off before recased runs, producing
// a false "worktree-only caf\u00e9/" unexamined directory row that claims the
// unchanged base directory is absent from the base.
func TestZZNFDBaseReviewNFDFolderOverExamineFiles(t *testing.T) {
	f := nfdBase(t, map[string]string{
		"cafe\u0301/f1.go": "package x\n",
		"cafe\u0301/f2.go": "package x\n",
		"cafe\u0301/f3.go": "package x\n",
		"cafe\u0301/f4.go": "package x\n",
	})
	f.remove("cafe\u0301")
	for _, name := range []string{"f1.go", "f2.go", "f3.go", "f4.go"} {
		f.write("caf\u00e9/"+name, "package x\n")
	}
	f.git("config", "core.precomposeunicode", "true")
	f.opts.ExamineFiles = 2

	cs := f.load()
	if len(cs.Files) != 0 {
		t.Fatalf("person sees %q for an unchanged NFD base folder over ExamineFiles; should see no rows", rows(cs))
	}
}
