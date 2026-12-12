package ui

// Restated zz_ss review attacks on the save fast path (review/speed-save
// 318eb2d6e) that failed only because they open files by t.TempDir's /var
// spelling, which the UI goroutine names by text (ui/DECISIONS.md, R102
// Doubt) while the workspace root is /private/var: the same scenarios and
// assertions, opening by the workspace's own spelling of its root.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

func rsSetup(t *testing.T, files map[string]string) (dir, root, base string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir = t.TempDir()
	root = filepath.Join(dir, "ws")
	var err error
	if base, err = NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	return dir, root, base
}

func rsSettleAll(w *Workspace, s *surface) {
	s.until("review idle", func() bool { return !w.rv.loading && !w.rv.again && !w.Busy() })
	s.settle()
}

func rsWaitFast(w *Workspace, s *surface, fastsBefore int) string {
	var text string
	s.until("fast refresh lands", func() bool {
		if w.rv.fasts > fastsBefore {
			text = w.ReviewText()
			return true
		}
		return false
	})
	return text
}

var asOfMinute = regexp.MustCompile(` as of [0-9]{2}:[0-9]{2}`)

func rsAssertCold(t *testing.T, w *Workspace, root, base, what string) {
	t.Helper()
	// The ignored-paths line says when the load ran (" as of 15:04", local time); a minute
	// can roll over between the warm read and the cold open, so the minute is not compared.
	got, want := asOfMinute.ReplaceAllString(w.ReviewText(), " as of HH:MM"), asOfMinute.ReplaceAllString(coldReviewText(t, root, base), " as of HH:MM")
	if got != want {
		t.Fatalf("%s: differs from cold:\ngot:\n%s\nwant:\n%s", what, got, want)
	}
}

// 3. Save a file outside the change set, then one that leaves the set (reverted to base),
// and an ignored file.
func TestRestateSaveOutsideSetThenLeavesSet(t *testing.T) {
	dir, root, base := rsSetup(t, map[string]string{
		"main.go":    "package main\n\nfunc main() {}\n",
		"clean.go":   "package main\n\nvar C = 1\n",
		".gitignore": "*.log\n",
	})
	os.WriteFile(filepath.Join(root, "skip.log"), []byte("ignored\n"), 0o644)
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	rsSettleAll(w, s)

	// Open clean.go (currently outside change set), edit and save -> enters set.
	w.openFile(s.h, filepath.Join(w.cfg.Root, "clean.go"), "clean.go", false)
	rsSettleAll(w, s)
	fasts := w.rv.fasts
	orig := "package main\n\nvar C = 1\n"
	w.FileEditor().ReplaceText(len(orig)-2, len(orig)-1, "2")
	w.Document().Save(false)
	w.Document().WaitSave()
	afterFast := rsWaitFast(w, s, fasts)
	rsSettleAll(w, s)
	// the ignored-paths line's minute may roll over between the two loads: not compared
	if got := w.ReviewText(); asOfMinute.ReplaceAllString(got, " as of HH:MM") != asOfMinute.ReplaceAllString(afterFast, " as of HH:MM") {
		t.Fatalf("entering change set: refresh != full:\nrefresh:\n%s\nfull:\n%s", afterFast, got)
	}
	rsAssertCold(t, w, root, base, "after clean.go enters set")

	// Revert clean.go back to base -> leaves set (0 items left).
	fasts = w.rv.fasts
	w.FileEditor().ReplaceText(len(orig)-2, len(orig)-1, "1")
	w.Document().Save(false)
	w.Document().WaitSave()
	afterFast = rsWaitFast(w, s, fasts)
	rsSettleAll(w, s)
	if got := w.ReviewText(); asOfMinute.ReplaceAllString(got, " as of HH:MM") != asOfMinute.ReplaceAllString(afterFast, " as of HH:MM") {
		t.Fatalf("leaving change set: refresh != full:\nrefresh:\n%s\nfull:\n%s", afterFast, got)
	}
	rsAssertCold(t, w, root, base, "after clean.go leaves set")

	// Save ignored file: Refresh refuses, full load runs, matches cold.
	w.openFile(s.h, filepath.Join(w.cfg.Root, "skip.log"), "skip.log", false)
	rsSettleAll(w, s)
	loads := w.rv.loads
	fasts = w.rv.fasts
	w.FileEditor().ReplaceText(0, 0, "more ")
	w.Document().Save(false)
	w.Document().WaitSave()
	s.until("full load after ignored save", func() bool { return w.rv.loads > loads && !w.Busy() })
	rsSettleAll(w, s)
	if w.rv.fasts != fasts {
		t.Fatalf("ignored file should not fast-refresh, fasts %d -> %d", fasts, w.rv.fasts)
	}
	rsAssertCold(t, w, root, base, "after saving ignored file")
}

// 5. A save refused (R106/R109), then the walk.
func TestRestateSaveRefusedThenWalk(t *testing.T) {
	dir, root, base := rsSetup(t, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"sub/a.go": "package sub\n\nvar A = 1\n",
	})
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	w.openFile(s.h, filepath.Join(w.cfg.Root, "sub/a.go"), "sub/a.go", false)
	rsSettleAll(w, s)

	// (a) R109 folder swap makes sub/a.go's save refused, yet updates d.seen.Hash
	// (view/document.go:958) so pollTab queues Refresh on sub/a.go.
	w.FileEditor().ReplaceText(0, 0, "// mine\n")
	sub := filepath.Join(root, "sub")
	swap := filepath.Join(root, "sub-old")
	if err := os.Rename(sub, swap); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(sub, "a.go"), []byte("package sub\n\nvar A = 99\n"), 0o644)

	tkt, _ := w.Document().SaveTicket(false)
	w.Document().WaitSave()
	if out, why := w.Document().WaitTicket(context.Background(), tkt); out != view.SaveRefused {
		t.Fatalf("expected SaveRefused after folder swap, got %v (%q)", out, why)
	}
	// Trigger the walk that follows a refused save (focus / watcher / reload).
	loads := w.rv.loads
	w.reviewDirty.Store(true)
	s.until("walk after refused save", func() bool { return w.rv.loads > loads && !w.Busy() })
	rsSettleAll(w, s)
	rsAssertCold(t, w, root, base, "after R109 SaveRefused and walk")

	// (b) Save refused when disk file replaced with non-text (R39/R106), then walk.
	w.openFile(s.h, filepath.Join(w.cfg.Root, "main.go"), "main.go", false)
	s.until("main tab", func() bool { return w.cur == w.tabs["main.go"] })
	w.FileEditor().ReplaceText(0, 0, "// unsaved\n")
	os.WriteFile(filepath.Join(root, "main.go"), []byte("\x00\x01\x02\x03"), 0o644)
	tkt2, _ := w.Document().SaveTicket(false)
	w.Document().WaitSave()
	if out, why := w.Document().WaitTicket(context.Background(), tkt2); out != view.SaveRefused {
		t.Fatalf("expected SaveRefused on non-text disk change, got %v (%q)", out, why)
	}
	loads = w.rv.loads
	w.reviewDirty.Store(true)
	s.until("walk after non-text SaveRefused", func() bool { return w.rv.loads > loads && !w.Busy() })
	rsSettleAll(w, s)
	rsAssertCold(t, w, root, base, "after non-text SaveRefused and walk")
}

// 6. Two tabs on one file (two hard-linked tabs, and splitTab).
func TestRestateTwoTabsOnOneFile(t *testing.T) {
	dir, root, base := rsSetup(t, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	if err := os.Link(filepath.Join(root, "other.go"), filepath.Join(root, "hard.go")); err != nil {
		t.Skipf("hard link unsupported: %v", err)
	}
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	w.openFile(s.h, filepath.Join(w.cfg.Root, "other.go"), "other.go", false)
	w.openFile(s.h, filepath.Join(w.cfg.Root, "hard.go"), "hard.go", false)
	w.openFile(s.h, filepath.Join(w.cfg.Root, "main.go"), "main.go", false)
	s.until("main active", func() bool {
		return w.cur == w.tabs["main.go"] && w.tabs["other.go"] != nil && w.tabs["hard.go"] != nil
	})
	rsSettleAll(w, s)

	// Write hard.go in place (modifies both hard.go and other.go) while saving main.go.
	f, err := os.OpenFile(filepath.Join(root, "hard.go"), os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("package main\n\nvar X = 77\n")
	f.Close()

	fasts := w.rv.fasts
	w.FileEditor().ReplaceText(0, 0, "// split\n")
	w.Document().Save(false)
	w.Document().WaitSave()
	afterFast := rsWaitFast(w, s, fasts)
	rsSettleAll(w, s)
	if !strings.Contains(afterFast, "X = 77") || !strings.Contains(afterFast, "split") {
		t.Fatalf("refresh missed save or hardlink update:\n%s", afterFast)
	}
	rsAssertCold(t, w, root, base, "after hard-linked tabs update")

	// Also splitTab on main.go (two views of one tab), save, then show review.
	w.splitTab(s.h)
	s.settle()
	w.FileEditor().ReplaceText(0, 0, "// two-views\n")
	w.Document().Save(false)
	w.Document().WaitSave()
	w.Run(s.h, CmdReviewPane)
	rsSettleAll(w, s)
	rsAssertCold(t, w, root, base, "after splitTab save")
}

// 9. Generated and binary files.
func TestRestateGeneratedAndBinaryFiles(t *testing.T) {
	dir, root, base := rsSetup(t, map[string]string{
		"main.go":   "package main\n\nfunc main() {}\n",
		"gen_pb.go": "// Code generated by protoc. DO NOT EDIT.\npackage main\n\nvar G = 1\n",
		"data.bin":  "\x00\x01\x02\x03",
		"morph.dat": "plain text\n",
	})
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	w.openFile(s.h, filepath.Join(w.cfg.Root, "gen_pb.go"), "gen_pb.go", false)
	rsSettleAll(w, s)

	// Edit generated file (unsavedHidden shows it), then save (hides back into SectionGenerated).
	fasts := w.rv.fasts
	w.FileEditor().ReplaceText(len("// Code generated by protoc. DO NOT EDIT.\npackage main\n\nvar G = "), len("// Code generated by protoc. DO NOT EDIT.\npackage main\n\nvar G = 1"), "2")
	w.Document().Save(false)
	w.Document().WaitSave()
	afterFast := rsWaitFast(w, s, fasts)
	rsSettleAll(w, s)
	if got := w.ReviewText(); asOfMinute.ReplaceAllString(got, " as of HH:MM") != asOfMinute.ReplaceAllString(afterFast, " as of HH:MM") {
		t.Fatalf("generated file save: refresh != full:\nrefresh:\n%s\nfull:\n%s", afterFast, got)
	}
	rsAssertCold(t, w, root, base, "after saving generated file")

	// Text->binary morph on save (morph.dat).
	w.openFile(s.h, filepath.Join(w.cfg.Root, "morph.dat"), "morph.dat", false)
	s.until("morph active", func() bool { return w.cur == w.tabs["morph.dat"] })
	rsSettleAll(w, s)
	fasts = w.rv.fasts
	w.FileEditor().ReplaceText(0, len("plain"), "bin\x00")
	w.Document().Save(false)
	w.Document().WaitSave()
	afterFast = rsWaitFast(w, s, fasts)
	rsSettleAll(w, s)
	if got := w.ReviewText(); asOfMinute.ReplaceAllString(got, " as of HH:MM") != asOfMinute.ReplaceAllString(afterFast, " as of HH:MM") {
		t.Fatalf("text->binary save: refresh != full:\nrefresh:\n%s\nfull:\n%s", afterFast, got)
	}
	rsAssertCold(t, w, root, base, "after text->binary save")

	// Binary file modified on disk while another open file is saved.
	w.openFile(s.h, filepath.Join(w.cfg.Root, "data.bin"), "data.bin", false)
	w.openFile(s.h, filepath.Join(w.cfg.Root, "main.go"), "main.go", false)
	s.until("main active", func() bool { return w.cur == w.tabs["main.go"] && w.tabs["data.bin"] != nil })
	rsSettleAll(w, s)
	os.WriteFile(filepath.Join(root, "data.bin"), []byte("\x00\xff\xfe\xfd\x00"), 0o644)
	fasts = w.rv.fasts
	w.FileEditor().ReplaceText(0, 0, "// bin\n")
	w.Document().Save(false)
	w.Document().WaitSave()
	afterFast = rsWaitFast(w, s, fasts)
	rsSettleAll(w, s)
	if got := w.ReviewText(); asOfMinute.ReplaceAllString(got, " as of HH:MM") != asOfMinute.ReplaceAllString(afterFast, " as of HH:MM") {
		t.Fatalf("binary open tab + save: refresh != full:\nrefresh:\n%s\nfull:\n%s", afterFast, got)
	}
	rsAssertCold(t, w, root, base, "after binary + save")
}

// 4. Save during a branch switch or commit (base moves).
func TestRestateSaveDuringBranchSwitchOrCommit(t *testing.T) {
	// (a) Base is "HEAD": commit advances HEAD before save -> fast refresh uses
	// stale base commit until full walk corrects it.
	dir, root, _ := rsSetup(t, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	os.WriteFile(filepath.Join(root, "other.go"), []byte("package main\n\nvar X = 2\n"), 0o644)
	l, s := openTestLoop(t, root, "HEAD", filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	rsSettleAll(w, s)

	// Commit other.go so HEAD moves, then save main.go before any full reload.
	runGitUI(t, root, "add", "other.go")
	runGitUI(t, root, "commit", "-qm", "commit other")

	fasts, loads0 := w.rv.fasts, w.rv.loads
	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, " println(\"x\") ")
	w.Document().Save(false)
	w.Document().WaitSave()
	afterFast := rsWaitFirstLanding(w, s, fasts, loads0)
	rsSettleAll(w, s)
	full := w.ReviewText()
	rsAssertCold(t, w, root, "HEAD", "Base=HEAD after commit and save")
	if afterFast != full {
		t.Errorf("FLICKER (Base=HEAD moved before save): first-landed rows differ from full walk:\nfast:\n%s\nfull:\n%s", afterFast, full)
	}

	// (b) Fixed commit base: branch switch / local branch created before save ->
	// GatherAfterSave replays stale leftWork until full walk corrects it.
	dir2, root2, c0 := rsSetup(t, map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
	})
	l2, s2 := openTestLoop(t, root2, c0, filepath.Join(dir2, "state"))
	defer l2.Close()
	w2 := l2.W
	rsSettleAll(w2, s2)

	// Create a local branch with a commit (changes readLeftWork / OnlyHere).
	runGitUI(t, root2, "checkout", "-qb", "side")
	os.WriteFile(filepath.Join(root2, "side.txt"), []byte("side\n"), 0o644)
	runGitUI(t, root2, "add", "side.txt")
	runGitUI(t, root2, "commit", "-qm", "side commit")
	runGitUI(t, root2, "checkout", "-q", "-")

	fasts2, loads20 := w2.rv.fasts, w2.rv.loads
	w2.FileEditor().ReplaceText(at, at, " println(\"y\") ")
	w2.Document().Save(false)
	w2.Document().WaitSave()
	afterFast2 := rsWaitFirstLanding(w2, s2, fasts2, loads20)
	rsSettleAll(w2, s2)
	full2 := w2.ReviewText()
	rsAssertCold(t, w2, root2, c0, "fixed base after branch+commit and save")
	if afterFast2 != full2 {
		t.Errorf("FLICKER (fixed base, branch/commit before save): first-landed rows have stale facts:\nfast:\n%s\nfull:\n%s", afterFast2, full2)
	}
}

// 7. A rename between save and walk (and case-only rename on APFS).
func TestRestateRenameBetweenSaveAndWalk(t *testing.T) {
	dir, root, base := rsSetup(t, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	rsSettleAll(w, s)

	fasts, loads0 := w.rv.fasts, w.rv.loads
	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, " println(\"pre-rename\") ")
	w.Document().Save(false)
	w.Document().WaitSave()
	rsWaitFirstLanding(w, s, fasts, loads0)

	// Rename other.go -> moved.go between Refresh and the full walk.
	if err := os.Rename(filepath.Join(root, "other.go"), filepath.Join(root, "moved.go")); err != nil {
		t.Fatal(err)
	}
	loads := w.rv.loads
	w.reviewDirty.Store(true)
	s.until("walk after rename", func() bool { return w.rv.loads > loads && !w.Busy() })
	rsSettleAll(w, s)
	rsAssertCold(t, w, root, base, "after rename between save and walk")

	// Case-only rename on case-insensitive APFS before a save: Refresh reads
	// Moved.go under its stale name instead of detecting Renamed other.go -> moved.go.
	if err := os.Rename(filepath.Join(root, "moved.go"), filepath.Join(root, "Moved.go")); err != nil {
		t.Fatal(err)
	}
	loads = w.rv.loads
	w.reviewDirty.Store(true)
	s.until("Moved.go loaded", func() bool { return w.rv.loads > loads && !w.Busy() })
	rsSettleAll(w, s)
	w.openFile(s.h, filepath.Join(w.cfg.Root, "Moved.go"), "Moved.go", false)
	w.openFile(s.h, filepath.Join(w.cfg.Root, "main.go"), "main.go", false)
	s.until("main active", func() bool { return w.cur == w.tabs["main.go"] && w.tabs["Moved.go"] != nil })
	rsSettleAll(w, s)
	// Case-rename Moved.go -> moved.go while open, then save main.go.
	if err := os.Rename(filepath.Join(root, "Moved.go"), filepath.Join(root, "moved.go")); err != nil {
		t.Fatal(err)
	}
	fasts, loads0 = w.rv.fasts, w.rv.loads
	w.FileEditor().ReplaceText(0, 0, "// c2\n")
	w.Document().Save(false)
	w.Document().WaitSave()
	afterFast := rsWaitFirstLanding(w, s, fasts, loads0)
	rsSettleAll(w, s)
	full := w.ReviewText()
	rsAssertCold(t, w, root, base, "after case-only rename of open file before save")
	if afterFast != full {
		t.Errorf("FLICKER (case-only rename on APFS): first-landed rows differ from full walk:\nfast:\n%s\nfull:\n%s", afterFast, full)
	}
}

// rsWaitFirstLanding waits for whichever load lands first after a save (the
// save's refresh, or the full load where the refresh was refused) and returns
// the review's text then: no landing may show rows the full load then
// changes.
func rsWaitFirstLanding(w *Workspace, s *surface, fasts, loads int) string {
	var text string
	s.until("the first load after the save lands", func() bool {
		if w.rv.fasts > fasts || w.rv.loads > loads {
			text = w.ReviewText()
			return true
		}
		return false
	})
	return text
}
