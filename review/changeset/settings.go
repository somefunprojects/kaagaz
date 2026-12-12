package changeset

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Local git settings (ruling 5's follow-on): what changes what git does
// here and no diff shows: the local ignore rules (info/exclude,
// core.excludesFile), the hooks folder (or core.hooksPath's), and the
// values of core.hooksPath, core.excludesFile and filter.* (git's list
// reads them with its config call at every load; the front's ruling on
// .git/config: values, not the file's stat, which git push -u rewrites).
// The first load of this session in a working tree records, in memory, the
// values, the set of watched paths and each path's stat (a folder: its own
// and its entries'); any difference later says "local git settings
// changed" (claim.LocalRulesChanged) until the session ends.

type settingsRecord struct {
	values, paths string
	stats         map[string]string
}

var settingsSeen struct {
	sync.Mutex
	m map[string]*settingsRecord // by the working tree's own git folder (a relative core.hooksPath names another folder in each worktree)
}

// settingsChanged reports whether repo's watched values, the set of
// watched paths or any path's stat is not as this session first saw them.
func settingsChanged(repo IgnoreRepo, values string, paths []string) bool {
	key := repo.GitDir
	if key == "" {
		key = repo.CommonDir
	}
	stats := map[string]string{}
	for _, p := range paths {
		stats[p] = settingsStat(p)
	}
	joined := strings.Join(paths, "\x00")
	settingsSeen.Lock()
	defer settingsSeen.Unlock()
	if settingsSeen.m == nil {
		settingsSeen.m = map[string]*settingsRecord{}
	}
	was, ok := settingsSeen.m[key]
	if !ok {
		settingsSeen.m[key] = &settingsRecord{values: values, paths: joined, stats: stats}
		return false
	}
	return was.values != values || was.paths != joined || !maps.Equal(was.stats, stats)
}

// settingsStat is p's stat (following a symlink, as git does), and for a
// folder its entries' too: names, sizes, times. "" when missing.
func settingsStat(p string) string {
	fi, err := diskguard.Stat(p)
	if err != nil {
		return ""
	}
	one := func(fi os.FileInfo) string {
		return fmt.Sprintf("%s %o %d %d;", fi.Name(), fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
	}
	out := one(fi)
	if !fi.IsDir() {
		return out
	}
	f, err := gitobj.OpenDir(p)
	if err != nil {
		return out
	}
	defer f.Close()
	ents, _ := f.Readdir(256)
	for _, e := range ents {
		out += one(e)
	}
	return out
}

// settingsPaths are the local settings files of repo: its ignore
// sources' files and its hooks folder (hooksPath as configured, "" for
// git's own).
func settingsPaths(src ignoreSources, repo IgnoreRepo, hooksPath string) []string {
	common := repo.CommonDir
	if common == "" {
		common = repo.GitDir
	}
	hooks := filepath.Join(common, "hooks")
	switch {
	case hooksPath == "":
	case strings.HasPrefix(hooksPath, "~/"):
		hooks = filepath.Join(getenv("HOME"), hooksPath[2:])
	case filepath.IsAbs(hooksPath):
		hooks = hooksPath
	default:
		hooks = filepath.Join(repo.Top, hooksPath)
	}
	return append(append([]string{}, src.local...), hooks)
}
