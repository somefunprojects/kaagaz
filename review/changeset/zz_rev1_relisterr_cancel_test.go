package changeset_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

type rev1RelistCancelGit struct {
	changeset.GitList
	f      *walkFix
	cancel context.CancelFunc
	lists  int
}

func (g *rev1RelistCancelGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	g.lists++
	if g.lists == 2 {
		g.cancel()
		return nil, ctx.Err()
	}
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if g.lists == 1 && err == nil {
		g.f.write("a.txt", "0\n")
	}
	return wl, err
}

// SMALL (fromgit.go:501-505,1282-1284; pre-existing on editor on the edited
// branch): when ctx is cancelled at the re-list, the loop breaks instead of
// returning ctx.Err(). gitTree returns nil error, loadFromGit runs
// loadIgnoreSources under the cancelled context (failing to read .git/config
// and dropping core.excludesFile), and settingsChanged records that broken
// path list into settingsSeen before finish() returns context.Canceled. Every
// subsequent clean load then falsely reports LocalRulesChanged=true.
func TestZZRev1RelistErrCancelPoisonsSettings(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "base\n")
	f.write("custom.ignore", "*.tmp\n")
	f.commit()
	f.git("config", "core.excludesFile", f.abs("custom.ignore"))
	f.write("a.txt", "0\n")
	time.Sleep(20 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	g := &rev1RelistCancelGit{GitList: gitsource.Git, f: f, cancel: cancel}
	o := f.opts
	o.MaxScans = 3
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs1, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if g.lists != 2 || !errors.Is(err, context.Canceled) || cs1 != nil {
		t.Fatalf("premise: lists=%d err=%v cs=%v", g.lists, err, cs1 != nil)
	}

	cs2 := f.load()
	if cs2.LocalRulesChanged {
		t.Fatalf("clean Load after cancelled re-list has LocalRulesChanged=true though no git setting changed (cancelled first load poisoned settingsSeen)")
	}
}
