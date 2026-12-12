package gounits

// Review of the promotion hints at f31225a (ruling R36: one review for
// crashes and wrong labels, none for completeness). Each case is a label
// that states something false about the change; none is a missed
// promotion.

import (
	"strings"
	"testing"
)

// wrong label: "error handling changed" for a local renamed throughout.
// errpath.go promises "a local renamed throughout is no change of error
// handling", but the renaming is applied only to the base side, and
// mentions() then decides the new side by ErrLike on the new name: err
// renamed to e leaves the new side with no error path at all, so every
// base statement reads as "changed or gone".
func TestZZReviewHintsErrRenamedThroughoutIsNoChange(t *testing.T) {
	wrap := func(body string) []byte {
		return []byte("func save(f file, data []byte) error {\n" + body + "}\n")
	}
	before := "\tif err := f.Write(data); err != nil {\n\t\treturn err\n\t}\n\treturn f.Close()\n"
	after := strings.ReplaceAll(before, "err", "e")
	if sig, suspect, ev := errChange(wrap(before), wrap(after)); sig != "" || suspect {
		t.Errorf("err renamed to e throughout, nothing else changed: %q suspect=%v (%s); want no signal", sig, suspect, ev)
	}
}

// wrong label: "error handling changed" where no error is involved.
// ErrLike takes every identifier starting with "err" (strings.HasPrefix),
// not the documented err, errFoo, fooErr: a local named errand, erratum or
// errant is "an error", and editing a loop over errands is labelled
// "error handling changed", a suspicion of 80 points.
func TestZZReviewHintsErrandIsNotAnError(t *testing.T) {
	wrap := func(body string) []byte {
		return []byte("func deliver(errands []string) {\n" + body + "}\n")
	}
	before := "\tfor _, errand := range errands {\n\t\tsend(errand, 1)\n\t}\n"
	after := "\tfor _, errand := range errands {\n\t\tsend(errand, 2)\n\t}\n"
	if sig, suspect, ev := errChange(wrap(before), wrap(after)); sig == SigErrHandling || suspect {
		t.Errorf("a loop over errands changed its constant: %q suspect=%v (%s); no error path is in this code", sig, suspect, ev)
	}
	for _, n := range []string{"errand", "errata", "errant", "erroneous"} {
		if ErrLike(n) {
			t.Errorf("ErrLike(%q) = true; the documented rule is err, errFoo, fooErr", n)
		}
	}
}

// wrong label: "test weakened: assertions removed" where no assertion was
// removed. The count is of every call of a selector named Error, Errorf,
// Fatal, ...: err.Error() is the error's method, not testing.TB's. A test
// that compares fmt.Sprint(err) in place of err.Error() keeps its t.Fatalf
// and is said to have lost an assertion (a suspicion of 80 points).
func TestZZReviewHintsErrDotErrorIsNoAssertion(t *testing.T) {
	const head = "package p\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n)\n\nfunc TestF(t *testing.T) {\n\terr := f()\n"
	old := head + "\tif got := err.Error(); got != \"x\" {\n\t\tt.Fatalf(\"got %q\", got)\n\t}\n}\n\nvar _ = fmt.Sprint\n"
	new := head + "\tif got := fmt.Sprint(err); got != \"x\" {\n\t\tt.Fatalf(\"got %q\", got)\n\t}\n}\n\nvar _ = fmt.Sprint\n"
	u := unitOf(t, old, new, true)
	if hasSig(u, SigTestWeakened) {
		for _, s := range u.Signals {
			if s.Signal == SigTestWeakened {
				t.Errorf("err.Error() replaced by fmt.Sprint(err), t.Fatalf kept: %q (%s); no assertion was removed", s.Signal, s.Evidence)
			}
		}
	}
}
