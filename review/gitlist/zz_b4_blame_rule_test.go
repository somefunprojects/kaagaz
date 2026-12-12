package gitlist

import "testing"

// b4: the ruling of 2026-12-05 makes a file binary only by a NUL in its
// first 8000 raw bytes (git's rule), everywhere. blameBinary still adds
// "not valid UTF-8", so a committed Latin-1 file gets no blame
// (Blame.Binary, ui noBlame: "show nothing") while the review, the file
// tab and the editor's own isBinaryRope call it text. git blame itself
// blames such a file line by line.
func TestZZB4BlameBinaryIsGitsRule(t *testing.T) {
	cases := map[string][]byte{
		"stray_latin1_byte": []byte("one\ncaf\xe9\nthree\n"),
		"late_nul_past_8000": append(make([]byte, 0, 9000), func() []byte {
			b := make([]byte, 8100)
			for i := range b {
				b[i] = 'a'
				if i%40 == 39 {
					b[i] = '\n'
				}
			}
			b[8050] = 0
			return b
		}()...),
	}
	for name, data := range cases {
		if blameBinary(data) {
			t.Errorf("%s: blameBinary=true for bytes with no NUL in the first 8000 (text by git's rule)", name)
		}
	}
}
