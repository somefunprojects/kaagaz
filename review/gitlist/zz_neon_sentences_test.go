package gitlist

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A repo with a configured filter driver and an untracked file matching
// the filter attribute (no tracked changed file uses it): git never ran
// the filter and the untracked file has no base blob, yet gitlist counts
// it in Filters.Used and claims git compared it through the filter and
// its base blob holds the filtered form.
func TestFilterWarningFalseForUntrackedFileOnly(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "filter.myf.clean", "cat")
	write(t, dir, ".gitattributes", "*.dat filter=myf\n")
	write(t, dir, "readme.txt", "hello\n")
	commitAll(t, dir)

	write(t, dir, "new.dat", "untracked bytes\n")

	_, res := list(t, dir, Options{})
	if res.Filters.Used != 0 {
		t.Fatalf("untracked new.dat has no base blob and was not compared through a filter, yet Filters.Used=%d sentence=%q",
			res.Filters.Used, res.Filters.Sentence())
	}
}

// A tracked file committed through a filter (its base blob holds the
// filtered bytes, not the bytes on disk) is renamed to a path that no
// longer matches the filter attribute. filterUse only checks Path, not
// OldPath, so gitlist sets Filters.Used=0 and falsely claims "no listed
// file uses one".
func TestFilterWarningSaysNoFileUsesFilterWhenRenamedAwayFromFilteredExt(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "filter.myf.clean", "sed s/PLAIN/FILTERED/g")
	write(t, dir, ".gitattributes", "*.dat filter=myf\n")
	write(t, dir, "a.dat", "PLAIN\n"+strings.Repeat("shared line\n", 20))
	commitAll(t, dir)

	git(t, dir, "mv", "a.dat", "a.txt")

	l, res := list(t, dir, Options{})
	r := rowOf(res, "a.txt")
	if r == nil || r.Status != Renamed || r.OldPath != "a.dat" {
		t.Fatalf("precondition: expected Renamed a.dat -> a.txt, got %+v", res.Rows)
	}
	baseBytes, err := l.Blob(context.Background(), r.BaseID, 1<<20)
	if err != nil || !strings.Contains(string(baseBytes), "FILTERED") {
		t.Fatalf("precondition: base blob should hold filtered form, got %q err=%v", baseBytes, err)
	}
	if res.Filters.Used == 0 {
		t.Fatalf("base blob holds filtered form for renamed a.dat -> a.txt, yet Filters.Used=0 sentence=%q",
			res.Filters.Sentence())
	}
}

// Global git config defines filter.lfs.clean/smudge, and the repo
// disables them with empty values (git's documented way to turn off a
// filter). filterDrivers ignores config values, so gitlist falsely
// claims git compared the file through the filter.
func TestFilterWarningFalseWhenDriverDisabledWithEmptyConfig(t *testing.T) {
	dir := newRepo(t)
	globalCfg := os.Getenv("GIT_CONFIG_GLOBAL")
	if err := os.WriteFile(globalCfg, []byte("[filter \"lfs\"]\n\tclean = false\n\tsmudge = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "config", "filter.lfs.clean", "")
	git(t, dir, "config", "filter.lfs.smudge", "")
	write(t, dir, ".gitattributes", "*.bin filter=lfs\n")
	write(t, dir, "a.bin", "plain1\n")
	commitAll(t, dir)
	write(t, dir, "a.bin", "plain2\n")

	_, res := list(t, dir, Options{})
	if res.Filters.Configured() {
		t.Fatalf("filter.lfs was disabled with empty commands, yet Drivers=%v Used=%d sentence=%q",
			res.Filters.Drivers, res.Filters.Used, res.Filters.Sentence())
	}
}

// When a required filter fails and gitlist retries with required=false
// (FiltersOptional=true), Claim() emits two contradictory sentences:
// one saying git compared it through the filter, and another saying git
// compared the files it filters by their bytes on disk.
func TestFilterWarningContradictsFilterFailedWhenRequiredFilterFails(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "filter.Weird.clean", "cat")
	write(t, dir, ".gitattributes", "*.dat filter=Weird\n")
	write(t, dir, "a.dat", "a\n")
	commitAll(t, dir)

	git(t, dir, "config", "filter.Weird.clean", "false")
	git(t, dir, "config", "filter.Weird.required", "true")
	write(t, dir, "a.dat", "b\n")

	_, res := list(t, dir, Options{})
	if !res.FiltersOptional {
		t.Fatalf("precondition: expected FiltersOptional=true, got %+v", res)
	}
	var hasThroughFilter, hasByDiskBytes bool
	for _, s := range res.Claim() {
		if strings.Contains(s, "git compared it through the filter") {
			hasThroughFilter = true
		}
		if strings.Contains(s, "compared the files it filters by their bytes on disk") {
			hasByDiskBytes = true
		}
	}
	if hasThroughFilter && hasByDiskBytes {
		t.Fatalf("Claim() contains contradictory filter sentences: %q", res.Claim())
	}
}

// When check-attr hits MaxOutput before checking later listed files,
// filterUse ignores res.over and returns Used=0, causing Claim() to
// falsely say "no listed file uses one" even though z_filtered.dat uses
// the filter.
func TestFilterCheckAttrCapFalselySaysNoListedFileUsesFilter(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "filter.myf.clean", "cat")
	write(t, dir, ".gitattributes", "*.dat filter=myf\n")
	write(t, dir, "z_filtered.dat", "a\n")
	commitAll(t, dir)
	pad := strings.Repeat("x", 80)
	for i := range 8 {
		write(t, dir, fmt.Sprintf("a%d_%s.txt", i, pad), "u\n")
	}
	write(t, dir, "z_filtered.dat", "b\n")

	// ls-files: 8 * ~89B = 712B; diff: 1 file ~135B; check-attr: 9 * ~106B = 954B.
	// MaxOutput=800 lets diff and ls-files finish cleanly while cutting
	// check-attr before z_filtered.dat.
	_, res := list(t, dir, Options{MaxOutput: 800})
	if rowOf(res, "z_filtered.dat") == nil {
		t.Fatalf("precondition: z_filtered.dat missing from rows: %q", paths(res))
	}
	if res.Filters.Used == 0 {
		t.Fatalf("check-attr was cut off by MaxOutput before z_filtered.dat, yet Filters.Used=0 sentence=%q (want Used=-1 or >=1)",
			res.Filters.Sentence())
	}
}

// Cancelling a caller's context (not a timeout) sets Detail="cancelled"
// and After=0, but Error.Sentence() ignores Detail for Kind==Timeout and
// produces the false sentence "did not finish within 0s and was stopped."
func TestCancelledContextSaysTimedOutAfterZeroSeconds(t *testing.T) {
	isolate(t)
	top := t.TempDir()
	started := filepath.Join(top, "started")
	g := fakeGit(t, answers(top, "2.50.0")+`
case "$*" in
*"rev-parse --verify"*) echo 0123456789012345678901234567890123456789; exit 0;;
*" diff "*) echo 1 > "`+started+`"; /bin/sleep 30; exit 0;;
esac
exit 0`)

	l, err := New(context.Background(), top, Options{Git: g, Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for range 200 {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()

	_, err = l.List(ctx, "")
	if err == nil {
		t.Fatal("expected error on cancelled context")
	}
	s := err.Error()
	if strings.Contains(s, "within 0s") {
		t.Fatalf("cancelled context produced false timeout sentence: %q", s)
	}
}
