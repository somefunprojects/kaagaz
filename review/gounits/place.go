package gounits

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxPlace is the most runes Place gives: a name read at a glance. The
// view cuts a place that its row cannot hold (view.Fit); this is no
// column count.
const MaxPlace = 36

// Place is the name an item's head shows for the declarations of keys (a
// Unit's Decls, as Decl.Key spells them). It is shown only; the keys stay
// the item's identity (matching, marks, the call order). A declaration of
// one name is its key; a const, var or type of several names is its names
// when they fit, else its first name and how many it declares
// ("const CmdComment … 70 names"). The declarations after the first that
// do not fit MaxPlace are left out and counted ("+2").
func Place(keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	// the most keys whose names, with the count of the rest, fit; each key
	// is at least one rune and ", ", so few are tried
	s, n := name(keys[0], MaxPlace), 1
	for ; n < len(keys); n++ {
		next := s + ", " + name(keys[n], MaxPlace)
		if utf8.RuneCountInString(next)+len(rest(len(keys)-n-1)) > MaxPlace {
			break
		}
		s = next
	}
	more := rest(len(keys) - n)
	if utf8.RuneCountInString(s)+len(more) > MaxPlace { // only when n is 1
		s = name(keys[0], MaxPlace-len(more))
	}
	return s + more
}

// rest is " +n", or "" for none.
func rest(n int) string {
	if n == 0 {
		return ""
	}
	return " +" + strconv.Itoa(n)
}

// name is key's shown name in at most room runes (Place).
func name(key string, room int) string {
	kind, names, _ := strings.Cut(key, " ")
	if kind != "const" && kind != "var" && kind != "type" || !strings.Contains(names, ",") {
		return clipRunes(key, room)
	}
	// a repeat's suffix ("#2"), shown as a declaration of one name shows
	// it: two "var _, _" blocks are told apart
	names, rep, ok := strings.Cut(names, "#")
	if ok {
		rep = "#" + rep
	}
	list := strings.Split(names, ",")
	if s := kind + " " + strings.Join(list, ", ") + rep; utf8.RuneCountInString(s) <= room {
		return s
	}
	first, count := kind+" "+list[0]+rep, strconv.Itoa(len(list))+" names"
	n := utf8.RuneCountInString(first)
	if n+len(" … ")-2+len(count) <= room { // "…" is one rune
		return first + " … " + count
	}
	// cut, so that it ends in "…": names are left out either way
	return clipRunes(first, min(room-len(count)-1, n-1)) + " " + count
}

// clipRunes is s cut to n runes, its last one "…" when cut.
func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	n = max(n, 1)
	i := 0
	for range n - 1 {
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	return s[:i] + "…"
}
