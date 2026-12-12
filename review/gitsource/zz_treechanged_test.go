package gitsource

import (
	"errors"
	"fmt"
	"os/exec"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitlist"
)

// treeChanged marks only a work-tree file changing under git's list.
func TestZZTreeChangedRule(t *testing.T) {
	failed := func(s string) error {
		return &gitlist.Error{Kind: gitlist.Failed, Call: "git diff", Exit: 128, Stderr: s, Output: s + "\n"}
	}
	for _, c := range []struct {
		err  error
		want bool
	}{
		{failed("fatal: stat 'sub/deeper/c.txt': No such file or directory"), true},
		{failed("fatal: stat 'a/b.txt': Not a directory"), true},
		{failed("error: short read while indexing f19.txt"), true},
		{fmt.Errorf("wrapped: %w", failed("fatal: stat 'x': No such file or directory")), true},
		{failed("fatal: stat 'x': Permission denied"), false},
		{&gitlist.Error{Kind: gitlist.Failed, Exit: 128, Stderr: "fatal: stat 'b.txt': No such file or directory",
			Output: "warning: in the working copy of 'a.txt', LF will be replaced by CRLF\nfatal: stat 'b.txt': No such file or directory\n"}, true},
		{&gitlist.Error{Kind: gitlist.Failed, Exit: 128, Output: "warning: fatal: stat 'b.txt': No such file or directory\n"}, false},
		{failed("fatal: .git/sharedindex.0123: index file open failed: No such file or directory"), false},
		{failed("fatal: unable to read 0123456789012345678901234567890123456789"), false},
		{&gitlist.Error{Kind: gitlist.NotRepo, Detail: "(fatal: cannot change to '/x/sub': No such file or directory)"}, false},
		{&gitlist.Error{Kind: gitlist.Timeout, Call: "git diff", Detail: "cancelled"}, false},
		{errors.New("fatal: stat 'x': No such file or directory"), false}, // not git's list's error
		{nil, false},
	} {
		if got := treeChanged(c.err); got != c.want {
			t.Errorf("treeChanged(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

// A git killed by SIGBUS (a file truncated under its mmap) is a tree
// change; one killed by SIGKILL is not.
func TestZZTreeChangedSignal(t *testing.T) {
	for sig, want := range map[string]bool{"BUS": true, "KILL": false} {
		werr := exec.Command("sh", "-c", "kill -"+sig+" $$").Run()
		var ee *exec.ExitError
		if !errors.As(werr, &ee) {
			t.Fatalf("kill -%s: %v", sig, werr)
		}
		err := &gitlist.Error{Kind: gitlist.Failed, Call: "git diff", Exit: -1}
		if got := treeChanged(wrapped{err, werr}); got != want {
			t.Errorf("SIG%s: treeChanged = %v, want %v", sig, got, want)
		}
	}
	c := changed{errors.New("x")}
	if !errors.Is(c, changeset.ErrTreeChanged) || c.Error() != "x" {
		t.Error("changed does not match ErrTreeChanged with git's words")
	}
}

// wrapped is a *gitlist.Error whose cause is werr, as gitlist builds one
// (its cause field is unexported).
type wrapped struct {
	e    *gitlist.Error
	werr error
}

func (w wrapped) Error() string   { return w.e.Error() }
func (w wrapped) Unwrap() []error { return []error{w.e, w.werr} }
