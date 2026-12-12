package posixpath

import "testing"

func TestRel(t *testing.T) {
	const root = "/remote/host/project"
	cases := []struct {
		name      string
		root      string
		raw       string
		allowRoot bool
		want      string
		ok        bool
	}{
		{"plain_rel", root, "a/b.go", false, "a/b.go", true},
		{"redundant_slashes_dots", root, "./a//./b.go", false, "a/b.go", true},
		{"preserve_dotdot_rel", root, "inner/../target.txt", false, "inner/../target.txt", true},
		{"preserve_dotdot_escape_rel", root, "escape/../secret.txt", false, "escape/../secret.txt", true},
		{"preserve_dotdot_with_dots", root, "./inner//./../target.txt", false, "inner/../target.txt", true},
		{"preserve_dotdot_abs", root, root + "/inner/../target.txt", false, "inner/../target.txt", true},
		{"preserve_dotdot_escape_abs", root, root + "/escape/../secret.txt", false, "escape/../secret.txt", true},
		{"preserve_trailing_dotdot", root, "inner/..", false, "inner/..", true},
		{"reject_empty", root, "", false, "", false},
		{"allow_empty_root", root, "", true, "", true},
		{"reject_nul", root, "a\x00b", false, "", false},
		{"reject_dot", root, ".", false, "", false},
		{"allow_dot_root", root, ".", true, "", true},
		{"reject_root_abs", root, root, false, "", false},
		{"reject_root_slash_abs", root, root + "/", false, "", false},
		{"allow_root_abs", root, root, true, "", true},
		{"reject_dotdot_only", root, "..", false, "", false},
		{"reject_leading_dotdot", root, "../secret.txt", false, "", false},
		{"reject_deep_escape", root, "a/../../secret.txt", false, "", false},
		{"reject_abs_escape", root, root + "/../secret.txt", false, "", false},
		{"reject_abs_deep_escape", root, root + "/a/../../secret.txt", false, "", false},
		{"reject_abs_outside", root, "/other/file.go", false, "", false},
		{"reject_prefix_collision", root, root + "2/file.go", false, "", false},
		{"reject_outside_dotdot_into_root", root, "/remote/host/other/../project/file.go", false, "", false},
		{"slash_root_abs", "/", "/inner/../target.txt", false, "inner/../target.txt", true},
		{"slash_root_self", "/", "/", false, "", false},
		{"slash_root_self_allowed", "/", "/", true, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Rel(tc.root, tc.raw, tc.allowRoot)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("Rel(%q, %q, %v) = (%q, %v), want (%q, %v)", tc.root, tc.raw, tc.allowRoot, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestJoin(t *testing.T) {
	cases := []struct {
		root, rel, want string
	}{
		{"/remote/host/project", "inner/../target.txt", "/remote/host/project/inner/../target.txt"},
		{"/remote/host/project/", "escape/../secret.txt", "/remote/host/project/escape/../secret.txt"},
		{"/remote/host/project", "", "/remote/host/project"},
		{"/", "inner/../target.txt", "/inner/../target.txt"},
		{"/", "", "/"},
	}
	for _, tc := range cases {
		if got := Join(tc.root, tc.rel); got != tc.want {
			t.Fatalf("Join(%q, %q) = %q, want %q", tc.root, tc.rel, got, tc.want)
		}
	}
}
