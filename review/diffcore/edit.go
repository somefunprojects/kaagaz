package diffcore

// edit replaces a[a0:a1] with b[b0:b1] in some pair of sequences (lines or
// tokens). It is the internal currency of the algorithms; hunks are built
// from line edits at the end.
type edit struct{ a0, a1, b0, b1 int }

func (e edit) empty() bool { return e.a0 == e.a1 && e.b0 == e.b1 }

// pure reports whether e only inserts or only deletes.
func (e edit) pure() bool { return e.a0 == e.a1 || e.b0 == e.b1 }

// size is the number of elements e touches on both sides.
func (e edit) size() int { return e.a1 - e.a0 + e.b1 - e.b0 }

// shift moves e by d elements on both sides.
func (e edit) shift(d int) edit { return edit{e.a0 + d, e.a1 + d, e.b0 + d, e.b1 + d} }

// editList accumulates edits in order, coalescing touching ones.
type editList []edit

func (l *editList) add(e edit) {
	if e.empty() {
		return
	}
	if n := len(*l); n > 0 {
		if last := &(*l)[n-1]; last.a1 == e.a0 && last.b1 == e.b0 {
			last.a1, last.b1 = e.a1, e.b1
			return
		}
	}
	*l = append(*l, e)
}
