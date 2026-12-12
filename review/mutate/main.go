// Command mutate checks that the tests of the review packages notice the
// loss of each defence: it copies the module to a temporary directory,
// applies one mutant at a time (an exact source replacement that disables a
// check, a hardening setting or a piece of the ledger), runs the tests that
// should catch it, and reports whether they did.
//
//	go run ./review/mutate            # every mutant
//	go run ./review/mutate -run cache # mutants whose name matches
//
// A mutant the tests do not notice ("SURVIVED") is a defence without a test,
// or one that another defence makes redundant; mutants listed with a reason
// in redundant are reported but do not fail the run. The exit status is 1 if
// any other mutant survives or a mutant no longer applies.
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// mutant replaces Find, which must occur exactly once in File, by Replace,
// and makes the edits in Also the same way.
type mutant struct {
	Name          string
	File          string
	Find, Replace string
	Also          []edit
	Pkgs          []string // packages to test, relative to the module
	Run           string   // -run regexp
}

type edit struct{ File, Find, Replace string }

func main() {
	only := flag.String("run", "", "only mutants whose name matches this `regexp`")
	keep := flag.Bool("keep", false, "keep the temporary copy")
	flag.Parse()
	root, err := moduleRoot()
	if err != nil {
		fatal(err)
	}
	tmp, err := os.MkdirTemp("", "kaagaz-mutate-")
	if err != nil {
		fatal(err)
	}
	if !*keep {
		defer os.RemoveAll(tmp)
	}
	if err := copyModule(root, tmp); err != nil {
		fatal(err)
	}
	re := regexp.MustCompile(*only)
	bad := 0
	for _, m := range mutants {
		if !re.MatchString(m.Name) {
			continue
		}
		verdict, detail := try(tmp, m)
		why, isRedundant := redundant[m.Name]
		switch {
		case verdict == "SURVIVED" && isRedundant:
			verdict = "SURVIVED (redundant: " + why + ")"
		case verdict == "SURVIVED", verdict == "NOT APPLIED":
			bad++
		}
		fmt.Printf("%-11s %s  %s\n", strings.SplitN(verdict, " ", 2)[0], m.Name, detail)
		if strings.HasPrefix(verdict, "SURVIVED (") {
			fmt.Printf("            %s\n", verdict)
		}
	}
	if bad > 0 {
		fmt.Printf("%d mutant(s) survived or no longer apply\n", bad)
		os.Exit(1)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "mutate:", err)
	os.Exit(2)
}

func moduleRoot() (string, error) {
	d, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d, nil
		}
		if filepath.Dir(d) == d {
			return "", fmt.Errorf("no go.mod above the current directory")
		}
		d = filepath.Dir(d)
	}
}

// copyModule copies go.mod, go.sum and the packages the review tests need.
func copyModule(root, dst string) error {
	for _, f := range []string{"go.mod", "go.sum"} {
		if data, err := os.ReadFile(filepath.Join(root, f)); err == nil {
			if err := os.WriteFile(filepath.Join(dst, f), data, 0o644); err != nil {
				return err
			}
		}
	}
	// internal: review/changeset imports internal/display.
	for _, dir := range []string{"review", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			if d.IsDir() {
				return os.MkdirAll(filepath.Join(dst, rel), 0o755)
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// try applies m in dir, runs its tests and restores the files.
func try(dir string, m mutant) (verdict, detail string) {
	for _, e := range append([]edit{{m.File, m.Find, m.Replace}}, m.Also...) {
		path := filepath.Join(dir, e.File)
		orig, err := os.ReadFile(path)
		if err != nil {
			return "NOT APPLIED", err.Error()
		}
		if n := strings.Count(string(orig), e.Find); n != 1 {
			return "NOT APPLIED", fmt.Sprintf("the text to replace occurs %d times in %s", n, e.File)
		}
		if err := os.WriteFile(path, []byte(strings.Replace(string(orig), e.Find, e.Replace, 1)), 0o644); err != nil {
			return "NOT APPLIED", err.Error()
		}
		defer os.WriteFile(path, orig, 0o644)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	args := append([]string{"test", "-count=1", "-timeout=5m", "-run", m.Run}, m.Pkgs...)
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KAAGAZ_SEEDS=2")
	out, err := cmd.CombinedOutput()
	switch {
	case err == nil:
		return "SURVIVED", ""
	case strings.Contains(string(out), "[build failed]") || strings.Contains(string(out), "[setup failed]"):
		return "BUILDFAIL", firstLine(string(out), "")
	}
	return "KILLED", firstLine(string(out), "--- FAIL")
}

func firstLine(out, prefix string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, prefix) && strings.TrimSpace(l) != "" {
			return strings.TrimSpace(l)
		}
	}
	return ""
}
