package diffcore

import "testing"

// Readability tests pin down where hunk boundaries land. Any position gives
// a correct diff; these check that the heuristics pick the one a reviewer
// expects.

func TestSlideFunctionInsertion(t *testing.T) {
	a := "func a() {\n}\n\nfunc c() {\n}\n"
	b := "func a() {\n}\n\nfunc b() {\n}\n\nfunc c() {\n}\n"
	want := "@@ 3,0 3,3\n+func b() {\n+}\n+\n"
	if got := diffLines(t, a, b); got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}

func TestSlideBlockInsertion(t *testing.T) {
	a := "func f() {\n    if a {\n        x()\n    }\n}\n"
	b := "func f() {\n    if a {\n        x()\n    }\n    if b {\n        y()\n    }\n}\n"
	want := "@@ 4,0 4,3\n+    if b {\n+        y()\n+    }\n"
	if got := diffLines(t, a, b); got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}

func TestReindentIsModification(t *testing.T) {
	a := "if x {\nfoo()\nbar()\n}\n"
	b := "if x {\n\tfoo()\n\tbar()\n}\n"
	want := "@@ 1,2 1,2\n-foo()\n-bar()\n+\tfoo()\n+\tbar()\n"
	if got := diffLines(t, a, b); got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}

func TestEOLChangeIsModification(t *testing.T) {
	want := "@@ 1,1 1,1\n-b\r\n+b\n"
	if got := diffLines(t, "a\nb\r\nc\n", "a\nb\nc\n"); got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}

func TestMergeTrivialGap(t *testing.T) {
	a := "x\n1\n2\n3\n}\n4\n5\n6\ny\n"
	b := "x\nA\nB\nC\n}\nD\nE\nF\ny\n"
	want := "@@ 1,7 1,7\n-1\n-2\n-3\n-}\n-4\n-5\n-6\n+A\n+B\n+C\n+}\n+D\n+E\n+F\n"
	if got := diffLines(t, a, b); got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
	// A non-trivial line between the hunks keeps them apart.
	a2 := "x\n1\n2\n3\nkeep()\n4\n5\n6\ny\n"
	b2 := "x\nA\nB\nC\nkeep()\nD\nE\nF\ny\n"
	if got := diffLines(t, a2, b2); got == want {
		t.Errorf("merged across a non-trivial line:\n%s", got)
	}
}

func innerOf(t *testing.T, a, b string) string {
	t.Helper()
	r := checkDiff(t, []byte(a), []byte(b), Options{})
	if len(r.Hunks) != 1 {
		t.Fatalf("got %d hunks, want 1", len(r.Hunks))
	}
	h := r.Hunks[0]
	out := ""
	pos := 0
	for _, e := range h.Inner {
		out += string(h.Old[pos:e.Base.Start])
		if e.Base.Len() > 0 {
			out += "[-" + string(h.Old[e.Base.Start:e.Base.End]) + "-]"
		}
		if e.Target.Len() > 0 {
			out += "{+" + string(h.New[e.Target.Start:e.Target.End]) + "+}"
		}
		pos = e.Base.End
	}
	return out + string(h.Old[pos:])
}

func TestInner(t *testing.T) {
	tests := []struct{ a, b, want string }{
		{"foo(a)\n", "foo(a, b)\n", "foo(a{+, b+})\n"},
		{"a, b\n", "a, x, b\n", "a, {+x, +}b\n"},
		{"func a(x int)\n", "func a(x, y int)\n", "func a(x{+, y+} int)\n"},
		{"x := compute(1)\n", "x := calculate(1)\n", "x := [-compute-]{+calculate+}(1)\n"},
		{"\tfoo()\n", "\t\tfoo()\n", "[-\t-]{+\t\t+}foo()\n"},
		{"a\r\n", "a\n", "a[-\r\n-]{+\n+}"},
		{"return computeTotal(items)\n", "return calculateSum(list)\n", "return [-computeTotal(items-]{+calculateSum(list+})\n"},
	}
	for _, tt := range tests {
		if got := innerOf(t, tt.a, tt.b); got != tt.want {
			t.Errorf("inner(%q, %q) = %q, want %q", tt.a, tt.b, got, tt.want)
		}
	}
}
