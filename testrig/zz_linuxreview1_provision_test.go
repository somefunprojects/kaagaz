package testrig

// Linux embed review 1 (2026-11-20): every pkg-config library a cgo file
// of the tree asks for on Linux must be installed by the guest's
// provisioning (testrig/vm/provision.sh), or `scripts/check linux-embed`
// fails at its build step on a freshly built guest ("Package 'xtst' ...
// not found", EMBED FAIL build). Found by running the tier on a fresh
// guest (KAAGAZ_VM_NAME=doctalk-testrig-drp) at b92b43b.
// Fails today: synth_linux.go needs xtst, provision.sh has no libxtst-dev.
//
//	go test ./testrig -run TestZZLinuxReview1ProvisionHasEveryCgoPkgConfig

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// devPackage is the Ubuntu package that ships NAME.pc.
var devPackage = map[string]string{
	"x11":            "libx11-dev",
	"xtst":           "libxtst-dev",
	"xi":             "libxi-dev",
	"xkbcommon":      "libxkbcommon-dev",
	"xkbcommon-x11":  "libxkbcommon-x11-dev",
	"egl":            "libegl-dev",
	"wayland-client": "libwayland-dev",
	"xcursor":        "libxcursor-dev",
	"xfixes":         "libxfixes-dev",
	"vulkan":         "libvulkan-dev",
}

func TestZZLinuxReview1ProvisionHasEveryCgoPkgConfig(t *testing.T) {
	prov, err := os.ReadFile(filepath.Join("vm", "provision.sh"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^#cgo pkg-config:(.*)$`)
	need := map[string][]string{}
	root := ".."
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			switch rel {
			case ".git", "refs", "spikes", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(b)
		if !strings.HasSuffix(path, "_linux.go") && !strings.Contains(src, "//go:build linux") {
			return nil
		}
		for _, m := range re.FindAllStringSubmatch(src, -1) {
			for _, lib := range strings.Fields(m[1]) {
				need[lib] = append(need[lib], rel)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(need) == 0 {
		t.Fatal("found no #cgo pkg-config line: the walk is broken")
	}
	libs := make([]string, 0, len(need))
	for l := range need {
		libs = append(libs, l)
	}
	sort.Strings(libs)
	for _, lib := range libs {
		pkg, ok := devPackage[lib]
		if !ok {
			t.Errorf("pkg-config %q (%v): no known Ubuntu package; add it to devPackage", lib, need[lib])
			continue
		}
		if !regexp.MustCompile(`(^|\s)` + regexp.QuoteMeta(pkg) + `(\s|$)`).Match(prov) {
			t.Errorf("pkg-config %q needed by %v: provision.sh does not install %s, so a fresh guest cannot build it", lib, need[lib], pkg)
		}
	}
}
