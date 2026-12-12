package rope

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/sumtree"
)

// Editor applies a batch of replacements to a rope. It edits in place the
// tree nodes it has already copied, so a batch of k nearby edits copies
// about one root-to-leaf path instead of k. Use it for multi-edit changes
// (a change set, multi-cursor typing); for a single edit Rope.Replace is
// equivalent. The zero value is an Editor of the empty text.
//
// The rope the Editor was created from, and every rope returned by its
// Rope method, are never modified (see sumtree.Mutable). An Editor is not
// safe for concurrent use.
type Editor struct {
	m *sumtree.Mutable[chunk, TextSummary] // nil means the empty text
}

// NewEditor returns an Editor whose text starts as r.
func NewEditor(r Rope) *Editor { return &Editor{m: r.t.Mutable()} }

func (e *Editor) mutable() *sumtree.Mutable[chunk, TextSummary] {
	if e.m == nil {
		e.m = new(sumtree.Mutable[chunk, TextSummary])
	}
	return e.m
}

// Len returns the current length in bytes.
func (e *Editor) Len() int { return e.mutable().Summary().Bytes }

// Rope returns the current text. The Editor stays usable.
func (e *Editor) Rope() Rope { return Rope{e.mutable().Freeze()} }

// Replace replaces bytes [start, end) of the current text with text. It
// panics as Rope.Replace does.
func (e *Editor) Replace(start, end int, text string) {
	m := e.mutable()
	total := m.Summary().Bytes
	if start < 0 || start > end || end > total {
		panic(fmt.Sprintf("rope: range [%d, %d) out of bounds [0, %d]", start, end, total))
	}
	if !utf8.ValidString(text) {
		panic("rope: Replace with invalid UTF-8")
	}
	if start == end && text == "" {
		return
	}
	if total == 0 {
		m.Splice(0, 0, appendChunks(nil, text)...)
		return
	}

	// The edit rewrites chunks [i, j]: those holding byte start-1 and byte
	// end-1 (or the first chunk, for offset 0).
	ci, first, firstBase := chunkAt(m, start)
	cj, last, lastBase := ci, first, firstBase
	if end > firstBase+len(first.s) {
		cj, last, lastBase = chunkAt(m, end)
	}
	head := first.s[:start-firstBase]
	tail := last.s[end-lastBase:]
	if len(head) < len(first.s) && !utf8.RuneStart(first.s[len(head)]) ||
		len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		panic(fmt.Sprintf("rope: range [%d, %d) splits a UTF-8 sequence", start, end))
	}
	i, j := ci.Index(), cj.Index()
	s := head + text + tail

	// Widen [i, j] rightwards until s can be re-chunked legally: unless it
	// ends the text, it must not end with the '\r' of a pair whose '\n'
	// starts the next chunk, nor leave a short chunk. Each step adds a whole
	// chunk, so this ends within a few steps. The left end needs no care: s
	// starts with the first byte of chunk i (head is empty only at offset
	// 0), so its seam with chunk i-1 is unchanged.
	var chunks []chunk
	for {
		atEnd := j+1 == m.Len()
		if !atEnd && strings.HasSuffix(s, "\r") {
			cj.Next()
			if next, _ := cj.Item(); strings.HasPrefix(next.s, "\n") {
				s += next.s
				j++
				continue
			}
			cj.Prev()
		}
		chunks = appendChunks(chunks[:0], s)
		if atEnd || len(chunks) > 0 && len(chunks[len(chunks)-1].s) >= minChunk {
			break
		}
		cj.Next()
		next, _ := cj.Item()
		s += next.s
		j++
	}
	m.Splice(i, j+1, chunks...)
}
