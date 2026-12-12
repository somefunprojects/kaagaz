package gitlist

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// When a required clean filter fails, List retries git diff with
// notRequired(cfg.drivers), which passes GIT_CONFIG_COUNT and GIT_CONFIG_KEY_0
// in c.env. runner.run prepends GIT_CONFIG_COUNT=1 / GIT_CONFIG_KEY_0=core.splitIndex
// / GIT_CONFIG_VALUE_0=false before c.env, so notRequired overwrites it and
// drops core.splitIndex=false. In a split-index repository, the retry writes a
// new .git/sharedindex.* inside the person's .git directory.
func TestZZIdxSplitIndexFilterRetryWritesSharedIndex(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "core.splitIndex", "true")
	git(t, dir, "config", "splitIndex.maxPercentChange", "0")
	write(t, dir, ".gitattributes", "f00.txt filter=fail\n")
	var names []string
	for i := range 30 {
		names = append(names, fmt.Sprintf("f%02d.txt", i))
		write(t, dir, names[i], fmt.Sprintf("line %d\n", i))
	}
	commitAll(t, dir)
	git(t, dir, "config", "filter.fail.clean", "false")
	git(t, dir, "config", "filter.fail.required", "true")

	write(t, dir, "f00.txt", "changed\n")
	touchAll(t, dir, names[1:]...)

	before := gitDirSnapshot(t, filepath.Join(dir, ".git"))
	_, res := list(t, dir, Options{})
	if !res.FiltersOptional {
		t.Fatalf("precondition: expected FiltersOptional=true, got false (rows %q, notes %q)", rowStatus(res), res.Notes)
	}
	sameGitDir(t, filepath.Join(dir, ".git"), before)
}

// Same GIT_CONFIG_COUNT collision as above, with splitIndex.sharedIndexExpire=now:
// git writes a new .git/sharedindex.<new> for the temporary index copy and
// deletes the old .git/sharedindex.<old> that the person's real .git/index
// still references. Once List deletes its temp copy, the person's own git
// commands fail with "index file open failed: No such file or directory".
func TestZZIdxSplitIndexFilterRetryCorruptsRealIndex(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "core.splitIndex", "true")
	git(t, dir, "config", "splitIndex.maxPercentChange", "0")
	git(t, dir, "config", "splitIndex.sharedIndexExpire", "now")
	write(t, dir, ".gitattributes", "f00.txt filter=fail\n")
	var names []string
	for i := range 30 {
		names = append(names, fmt.Sprintf("f%02d.txt", i))
		write(t, dir, names[i], fmt.Sprintf("line %d\n", i))
	}
	commitAll(t, dir)
	git(t, dir, "config", "filter.fail.clean", "false")
	git(t, dir, "config", "filter.fail.required", "true")

	// Past sharedIndexExpire=now so git prunes the old shared index on write.
	time.Sleep(1100 * time.Millisecond)
	write(t, dir, "f00.txt", "changed\n")
	touchAll(t, dir, names[1:]...)

	before := gitDirSnapshot(t, filepath.Join(dir, ".git"))
	_, res := list(t, dir, Options{})
	if !res.FiltersOptional {
		t.Fatalf("precondition: expected FiltersOptional=true, got false (rows %q, notes %q)", rowStatus(res), res.Notes)
	}
	sameGitDir(t, filepath.Join(dir, ".git"), before)
	if out, err := execGit(dir, "status", "--short").CombinedOutput(); err != nil {
		t.Errorf("person's git status failed after List: %v\n%s", err, out)
	}
}
