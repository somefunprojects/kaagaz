package changeset

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// Reviewer test (ignore-rules-complete): random configuration
// files (case of section and key, subsections, legacy dotted sections,
// quoting, escapes, inline comments, continuations, CRLF, include chains
// with relative and ~/ paths) read by our reader and by git config; where
// git reads the configuration, the values of core.excludesFile and
// core.ignorecase must agree and we must not refuse a file git reads.

var cfgSections = []string{"[core]", "[Core]", "[CORE]", "[core \"x\"]", "[core.x]", "[core ]", "[ core]", "[other]",
	"[core] ", "[core]\t", "[include]", "[Include]", "[include \"x\"]", "[core \"a\\\"b\"]", "[core \"\"]"}

var cfgKeys = []string{"excludesFile", "excludesfile", "EXCLUDESFILE", "excludes-file", "excludesFile2", "ignorecase", "ignoreCase", "path"}

var cfgVals = []string{"~/ex", "/abs/ex", "rel/ex", "\"~/a b\"", "~/a\\\"q", "\"a;b#c\"", "x ; c", "x# c", "x\\\ny",
	"\"q\" tail", "  lead", "trail  ", "\"\"", "", "\\t", "\\n", "\\z", "true", "false", "yes", "0", "\"open", "a\\\\b", "inc1", "~/inc2"}

func genConfig(rnd *rand.Rand, includes bool) string {
	eol := "\n"
	if rnd.Intn(4) == 0 {
		eol = "\r\n"
	}
	var b strings.Builder
	for i := 0; i < 1+rnd.Intn(5); i++ {
		switch rnd.Intn(6) {
		case 0:
			b.WriteString("# comment" + eol)
		case 1:
			b.WriteString("; c" + eol)
		}
		b.WriteString(cfgSections[rnd.Intn(len(cfgSections))])
		if rnd.Intn(3) == 0 {
			b.WriteString(eol)
		} else {
			b.WriteString(" ")
		}
		for j := 0; j < 1+rnd.Intn(3); j++ {
			k := cfgKeys[rnd.Intn(len(cfgKeys))]
			if !includes && k == "path" {
				k = "excludesFile"
			}
			b.WriteString("\t" + k)
			switch rnd.Intn(8) {
			case 0: // no value
			default:
				sp := []string{" = ", "=", " =", "= ", "\t=\t"}[rnd.Intn(5)]
				b.WriteString(sp + cfgVals[rnd.Intn(len(cfgVals))])
			}
			b.WriteString(eol)
		}
	}
	return b.String()
}

func TestZZRevRandomConfigOracle(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	dir := e.newIgnRepo(t)
	seed := time.Now().UnixNano()
	if v := os.Getenv("ZZ_CONFIG_SEED"); v != "" {
		fmt.Sscan(v, &seed)
	}
	t.Logf("seed %d (ZZ_CONFIG_SEED repeats it)", seed)
	rnd := rand.New(rand.NewSource(seed))
	n := 400
	if testing.Short() {
		n = 80
	}
	fails := 0
	// value, set, config valid (a syntax error: git's "bad config line";
	// a semantic refusal such as a missing value is not counted)
	gitGet := func(key string) (string, bool, bool, bool) {
		cmd := testgit.Command("", "config", "--global", "--includes", "--get", key)
		cmd.Dir, cmd.Env = dir, e.git
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
				return "", false, true, false
			}
			// git stops on any configuration it refuses (syntax, an
			// include.path without a value...): then there is no git
			// verdict to match; what we do is a degradation, not checked.
			return "", false, false, true
		}
		return strings.TrimSuffix(string(out), "\n"), true, true, false
	}
	for iter := 0; iter < n && fails < 5; iter++ {
		g := genConfig(rnd, true)
		inc1 := genConfig(rnd, true)
		inc2 := genConfig(rnd, false)
		os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte(g), 0o644)
		os.WriteFile(filepath.Join(e.home, "inc1"), []byte(inc1), 0o644)
		os.WriteFile(filepath.Join(e.home, "inc2"), []byte(inc2), 0o644)
		cr := &configReader{env: os.Getenv}
		cr.file(filepath.Join(e.home, ".gitconfig"), 0)
		for _, key := range []string{"core.excludesfile", "core.ignorecase"} {
			gv, gset, gok, semantic := gitGet(key)
			if semantic {
				break // git stops on a semantic error (missing value...): no verdict to compare
			}
			ov, oset := cr.last(key)
			if key == "core.excludesfile" {
				if p, ok := cr.lastPath(key); ok {
					ov, oset = p.raw, true
				}
			}
			ourBad := false
			for _, nt := range cr.notes {
				if strings.Contains(nt, "bad configuration") {
					ourBad = true
				}
			}
			var bad string
			switch {
			case !gok && !ourBad:
				bad = fmt.Sprintf("git refuses the configuration, we read %s=%q (set %v)", key, ov, oset)
			case gok && ourBad:
				bad = fmt.Sprintf("git reads it (%s=%q set %v), we refuse: %q", key, gv, gset, cr.notes)
			case gok && (gset != oset || gset && gv != ov && !(gv == "" && ov == "true")):
				bad = fmt.Sprintf("%s: git %q (set %v), ours %q (set %v)", key, gv, gset, ov, oset)
			}
			if bad != "" {
				fails++
				t.Errorf("iteration %d: %s\n~/.gitconfig: %q\n~/inc1: %q\n~/inc2: %q", iter, bad, g, inc1, inc2)
				break
			}
		}
	}
}
