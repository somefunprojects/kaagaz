package reviewdoc

import "testing"

// EndsKept concatenates Old and New before stripping "\r\n" to look for a lone
// "\r". When Old ends with a lone "\r" and New starts with "\n", the boundary
// forms a fake "\r\n" that is stripped away, so EndsKept wrongly reports true
// even though Old had a lone CR terminator and New did not.
func TestZZNeonEndsKeptCrossBoundaryCR(t *testing.T) {
	p := Part{
		Lines: true,
		Old:   []byte("a\r"),
		New:   []byte("\nb"),
	}
	if p.EndsKept() {
		t.Fatalf("EndsKept() = true for Old=%q (lone CR) and New=%q (LF + unterminated); want false", p.Old, p.New)
	}
}
