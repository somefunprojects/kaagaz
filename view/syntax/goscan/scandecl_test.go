package goscan

import (
	"testing"

	"github.com/somefunprojects/kaagaz/view/syntax"
)

func TestScanDecl(t *testing.T) {
	t.Run("generic_method", func(t *testing.T) {
		line := "func (r *Box[K, V]) Get(k K) (V, bool)"
		spans := ScanDecl(line)
		for _, w := range []want{
			{"func", 0, K},
			{"r", 0, P},
			{"Box", 0, T},
			{"K", 0, T},
			{"V", 0, T},
			{"Get", 0, F},
			{"k", 0, P},
			{"K", 1, T},
			{"V", 1, T},
			{"bool", 0, T},
		} {
			at := nth(line, w.word, w.n)
			if at < 0 {
				t.Fatalf("missing %q #%d", w.word, w.n)
			}
			if got := classAt(spans, at); got != w.c {
				t.Errorf("%q #%d: class %d, want %d", w.word, w.n, got, w.c)
			}
		}
	})

	t.Run("multiline_truncated_with_ellipsis", func(t *testing.T) {
		line := "func (r *Box[K, V]) Update(k K, …"
		spans := ScanDecl(line)
		for _, w := range []want{
			{"func", 0, K},
			{"Box", 0, T},
			{"K", 0, T},
			{"V", 0, T},
			{"Update", 0, F},
			{"K", 1, T},
		} {
			at := nth(line, w.word, w.n)
			if got := classAt(spans, at); got != w.c {
				t.Errorf("%q #%d: class %d, want %d", w.word, w.n, got, w.c)
			}
		}
		if got := classAt(spans, len(line)-len("…")); got != syntax.Plain {
			t.Errorf("ellipsis class = %d, want Plain", got)
		}
	})

	t.Run("type_struct", func(t *testing.T) {
		line := "type chgState struct"
		spans := ScanDecl(line)
		for _, w := range []want{
			{"type", 0, K},
			{"chgState", 0, T},
			{"struct", 0, K},
		} {
			at := nth(line, w.word, w.n)
			if got := classAt(spans, at); got != w.c {
				t.Errorf("%q: class %d, want %d", w.word, got, w.c)
			}
		}
	})
}
