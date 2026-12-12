package gounits

import (
	"fmt"
	"go/token"
	"strings"
)

// Error handling as one class (ruling R36). Three rounds of review found
// a lost error that a count of "err != nil" did not see (a count cancels;
// a count per source cancels for one callee; a return of nil, an inverted
// comparison, a narrowed check, a blank assignment and a changed wrap verb
// change no count). The rule is now coarse and has no cases: the tokens of
// a declaration's error paths, in order, are compared between the sides,
// statement by statement. A statement of the base that the new side has
// not (changed or gone), or a blank assignment of a call that the new side
// gained, is "error handling changed", a suspicion; statements gained and
// none lost is "error handling added", points only (new handling is read
// like any new code, and the same check added at thirty places folds). It
// is a hint: it reads tokens, not types, and misses an error held in a
// name that does not say so.
//
// A declaration's tokens (comments dropped) are cut into statements at
// ";", "{" and "}"; the header of an if, else, for or switch runs to its
// "{" (a ";" or a braced literal inside it does not end it). A statement
// mentions an error when it holds
//   - an identifier named like an error (ErrLike: err, errs, errFoo,
//     err2, ErrFoo, fooErr, error and the package errors; not errand), or
//   - fmt.Errorf, or
//   - a blank assignment of a call: "_" left of "=" or ":=", a "(" right
//     of it, and no range.
//
// A statement that starts with func (a function's header, whose change is
// a signature change) mentions none.
//
// Names are compared as written, but for a renaming: when as many plain
// names (not called, not selected) vanished from the declaration as
// appeared in it, the k-th that vanished is read as the k-th that appeared
// (by first occurrence), so a local renamed throughout is no change of
// error handling, and one existing name put where another was is. A
// renamed name is an error on both sides when either spelling is named
// like one: err renamed to e throughout keeps its path, under its new name.
//
// The error path is every statement that mentions an error,
// and every token of a block whose header (if, else if, for, switch)
// mentions one, of the else that follows such a block, and of the blocks
// inside them: the returns of an "if err != nil" are in it.

// region is d's lines as bytes.
func (s *Side) region(d *Decl) []byte {
	return s.Src[s.Text.LineStart(d.Region.Start):s.Text.LineStart(d.Region.End)]
}

type errTok struct {
	t   token.Token
	lit string
}

// errStmt is one statement of an error path: its tokens as text, and
// whether it assigns a call to blank.
type errStmt struct {
	text    string
	discard bool
}

func errScan(src []byte) []errTok {
	var ts []errTok
	eachToken(src, false, func(_ int, t token.Token, lit string) {
		if t == token.SEMICOLON {
			lit = ""
		}
		ts = append(ts, errTok{t, lit})
	})
	return ts
}

// plainNames lists the plain names of ts (identifiers with no "." before
// and no "(" after), each once, by first occurrence.
func plainNames(ts []errTok) []string {
	var out []string
	seen := map[string]bool{}
	for i, x := range ts {
		if x.t != token.IDENT || i > 0 && ts[i-1].t == token.PERIOD || i+1 < len(ts) && ts[i+1].t == token.LPAREN {
			continue
		}
		if !seen[x.lit] {
			seen[x.lit] = true
			out = append(out, x.lit)
		}
	}
	return out
}

// errChange compares the error paths of a declaration's two sides and
// returns the signal ("" for none), whether it is a suspicion, and the
// evidence.
func errChange(old, new []byte) (signal string, suspect bool, evidence string) {
	ots, nts := errScan(old), errScan(new)
	// The renaming: the k-th plain name that vanished is the k-th that
	// appeared, when as many did.
	on, nn := plainNames(ots), plainNames(nts)
	var gone, came []string
	inOld, inNew := map[string]bool{}, map[string]bool{}
	for _, n := range on {
		inOld[n] = true
	}
	for _, n := range nn {
		inNew[n] = true
	}
	for _, n := range on {
		if !inNew[n] {
			gone = append(gone, n)
		}
	}
	for _, n := range nn {
		if !inOld[n] {
			came = append(came, n)
		}
	}
	rename, back := map[string]string{}, map[string]string{}
	if len(gone) == len(came) {
		for k := range gone {
			rename[gone[k]], back[came[k]] = came[k], gone[k]
		}
	}
	// A name is an error on both sides or on neither: a renamed name is an
	// error when either of its spellings is named like one.
	os := errPath(ots, rename, func(n string) bool { return ErrLike(n) || ErrLike(rename[n]) })
	ns := errPath(nts, nil, func(n string) bool { return ErrLike(n) || ErrLike(back[n]) })
	// The base's statements, in order, among the new side's.
	j := 0
	var gained []errStmt
	lost := ""
	for _, o := range os {
		k := j
		for k < len(ns) && ns[k].text != o.text {
			k++
		}
		if k == len(ns) {
			lost = o.text
			break
		}
		gained = append(gained, ns[j:k]...)
		j = k + 1
	}
	switch {
	case lost != "":
		return SigErrHandling, true, "a statement of its error paths (checks, their branches, wraps, discards) changed or is gone: " + lost
	case j < len(ns):
		gained = append(gained, ns[j:]...)
	}
	for _, g := range gained {
		if g.discard {
			return SigErrHandling, true, "a call's result is now assigned to blank: " + g.text
		}
	}
	if len(gained) > 0 {
		return SigErrAdded, false, fmt.Sprintf("%d statements gained in its error paths, none lost, e.g. %s", len(gained), gained[0].text)
	}
	return "", false, ""
}

// errPath returns the error-path statements of the declaration ts, in
// order. What is on the path is decided by isErr on the names as written;
// rename gives plain names another spelling in the statements' text.
func errPath(ts []errTok, rename map[string]string, isErr func(string) bool) []errStmt {
	var out []errStmt
	blankCall := func(seg []errTok) bool {
		blank, assigned, call, ranged := false, false, false, false
		for _, x := range seg {
			switch x.t {
			case token.IDENT:
				if x.lit == "_" && !assigned {
					blank = true
				}
			case token.ASSIGN, token.DEFINE:
				assigned = true
			case token.LPAREN:
				call = call || assigned
			case token.RANGE:
				ranged = true
			}
		}
		return blank && assigned && call && !ranged
	}
	mentions := func(seg []errTok) bool {
		if len(seg) > 0 && seg[0].t == token.FUNC {
			return false // a declaration's header: its change is a signature change
		}
		for i, x := range seg {
			if x.t != token.IDENT {
				continue
			}
			if isErr(x.lit) {
				return true
			}
			if x.lit == "Errorf" && i >= 2 && seg[i-1].t == token.PERIOD && seg[i-2].t == token.IDENT && seg[i-2].lit == "fmt" {
				return true
			}
		}
		return blankCall(seg)
	}
	mark := func(from, to int) {
		to = min(to, len(ts))
		if from >= to {
			return
		}
		var b strings.Builder
		for i, x := range ts[from:to] {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			k := from + i
			if to, ok := rename[x.lit]; ok && x.t == token.IDENT && !(k > 0 && ts[k-1].t == token.PERIOD) && !(k+1 < len(ts) && ts[k+1].t == token.LPAREN) {
				b.WriteString(to)
			} else if x.lit != "" {
				b.WriteString(x.lit)
			} else {
				b.WriteString(x.t.String())
			}
		}
		out = append(out, errStmt{b.String(), blankCall(ts[from:to])})
	}
	isHeader := func(t token.Token) bool {
		return t == token.IF || t == token.ELSE || t == token.FOR || t == token.SWITCH
	}
	var stack []bool // open blocks: is it an error block
	inside := func() bool { return len(stack) > 0 && stack[len(stack)-1] }
	start, paren, lit, afterErr := 0, 0, 0, false
	for i, x := range ts {
		header := start < i && isHeader(ts[start].t)
		switch x.t {
		case token.LPAREN, token.LBRACK:
			paren++
		case token.RPAREN, token.RBRACK:
			paren--
		case token.LBRACE:
			if header && (paren > 0 || lit > 0) {
				lit++
				continue
			}
			m := mentions(ts[start:i])
			block := inside() || header && m || start < i && ts[start].t == token.ELSE && afterErr
			if m || block {
				mark(start, i+1)
			}
			stack = append(stack, block)
			start, paren, afterErr = i+1, 0, false
		case token.RBRACE:
			if lit > 0 {
				lit--
				continue
			}
			if inside() {
				mark(start, i+1)
			} else if mentions(ts[start:i]) {
				mark(start, i)
			}
			afterErr = false
			if n := len(stack); n > 0 {
				afterErr, stack = stack[n-1], stack[:n-1]
			}
			start, paren = i+1, 0
		case token.SEMICOLON:
			if header || lit > 0 {
				continue
			}
			if inside() || mentions(ts[start:i]) {
				mark(start, i+1)
			}
			start, paren, afterErr = i+1, 0, false
		}
	}
	if start < len(ts) && mentions(ts[start:]) {
		mark(start, len(ts))
	}
	return out
}
