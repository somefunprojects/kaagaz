package main

import (
	"runtime/debug"
	"testing"
)

// TestZZVersionHostPrefixPathBeatsKaagaz: a host module whose path is a parent
// prefix of kaagaz's path must not be chosen over the kaagaz dependency holding
// cmd/kgz, and the host's own VCS stamp must never be printed as kaagaz's.
func TestZZVersionHostPrefixPathBeatsKaagaz(t *testing.T) {
	const hostRev = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cases := []struct {
		name string
		bi   *debug.BuildInfo
		want string
	}{
		{
			name: "host_prefix_with_vcs",
			bi: &debug.BuildInfo{
				Path:     kgzPkg,
				Main:     debug.Module{Path: "github.com/somefunprojects", Version: "(devel)"},
				Settings: vcs(hostRev, "true"),
				Deps: []*debug.Module{
					{Path: "github.com/somefunprojects/kaagaz", Version: "v0.1.0"},
				},
			},
			want: "kgz v0.1.0",
		},
		{
			name: "host_prefix_tagged_with_kaagaz_replace",
			bi: &debug.BuildInfo{
				Path: kgzPkg,
				Main: debug.Module{Path: "github.com/somefunprojects", Version: "v9.0.0"},
				Deps: []*debug.Module{
					{
						Path:    "github.com/somefunprojects/kaagaz",
						Version: "v0.1.0",
						Replace: &debug.Module{Path: "../kaagaz", Version: "(devel)"},
					},
				},
			},
			want: "kgz v0.1.0 (replaced: ../kaagaz)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := versionLine(tc.bi, true); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestZZVersionParentDepBeatsKaagaz: bi.Deps is sorted lexicographically by
// cmd/go, so a parent-path dependency always appears before its nested module.
// The longest matching module path holds kgz, not the first prefix match.
func TestZZVersionParentDepBeatsKaagaz(t *testing.T) {
	bi := &debug.BuildInfo{
		Path: kgzPkg,
		Main: debug.Module{Path: "example.com/host", Version: "(devel)"},
		Deps: []*debug.Module{
			{Path: "github.com/somefunprojects", Version: "v9.0.0"},
			{Path: "github.com/somefunprojects/kaagaz", Version: "v0.1.0"},
		},
	}
	want := "kgz v0.1.0"
	if got := versionLine(bi, true); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestZZVersionExactModulePathMatch: a module whose path equals bi.Path exactly
// holds the package; requiring a trailing "/" misses it and lets a parent module
// win (even overwriting bi.Main with a parent dependency).
func TestZZVersionExactModulePathMatch(t *testing.T) {
	const rev = "6717eb06e1a2b3c4d5e6f708192a3b4c5d6e7f80"
	cases := []struct {
		name string
		bi   *debug.BuildInfo
		want string
	}{
		{
			name: "dep_exact_path",
			bi: &debug.BuildInfo{
				Path: kgzPkg,
				Main: debug.Module{Path: "example.com/host", Version: "(devel)"},
				Deps: []*debug.Module{
					{Path: "github.com/somefunprojects/kaagaz", Version: "v0.1.0"},
					{Path: kgzPkg, Version: "v0.2.0"},
				},
			},
			want: "kgz v0.2.0",
		},
		{
			name: "main_exact_path_with_parent_dep",
			bi: &debug.BuildInfo{
				Path:     kgzPkg,
				Main:     debug.Module{Path: kgzPkg, Version: "(devel)"},
				Settings: vcs(rev, "false"),
				Deps: []*debug.Module{
					{Path: "github.com/somefunprojects/kaagaz", Version: "v0.1.0"},
				},
			},
			want: "kgz devel (rev 6717eb06e1a2)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := versionLine(tc.bi, true); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
