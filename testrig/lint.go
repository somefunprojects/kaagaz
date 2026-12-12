package testrig

import (
	"errors"
	"fmt"
	"strconv"
)

// A scenario is green only if it proved something. lint refuses, before
// anything runs, a scenario that cannot: no step at all (an empty file, or
// a script that fell below a "-- NAME --" line and became a file's text),
// no assertion (expect, wait for an expectation, frame-is: "wait idle"
// alone asserts nothing about the editor), or an assertion that holds of
// every editor ("~" with an empty value). The runner refuses the rest of
// what reads as an assertion and is none where it runs: numbers that do
// not parse, frame-is regions outside the grid (probes.go).

// usageError is a step that is wrong as written: no frame can make it
// hold, so "wait" gives up at once instead of after its time.
type usageError struct{ err error }

func (u usageError) Error() string { return u.err.Error() }
func (u usageError) Unwrap() error { return u.err }

func usage(f string, a ...any) error {
	return usageError{fmt.Errorf("usage: "+f, a...)}
}

// count reads a positive count.
func count(s string) (int, error) {
	k, err := strconv.Atoi(s)
	if err != nil || k < 1 {
		return 0, usage("a count from 1, not %q", s)
	}
	return k, nil
}

// vacuous refuses an expectation that holds whatever the probe says.
func vacuous(op, val string) error {
	if op == "~" && val == "" {
		return usageError{errors.New(`"~" with an empty value holds of every text: say what it must contain`)}
	}
	return nil
}

// lint checks a parsed scenario before it runs.
func lint(sc *Scenario) error {
	if len(sc.Lines) == 0 {
		if len(sc.Order) > 0 {
			return fmt.Errorf("no steps: the file starts with the section %q, so every line after it is that section's text (the script comes first)", sc.Order[0])
		}
		return errors.New("no steps: a scenario that does nothing proves nothing")
	}
	asserts := 0
	for _, l := range sc.Lines {
		args := l.Words[1:]
		switch l.Words[0] {
		case "frame-is":
			asserts++
		case "wait":
			if len(args) == 1 && args[0] == "idle" {
				continue
			}
			fallthrough
		case "expect":
			asserts++
			if len(args) >= 2 {
				op, val := args[len(args)-2], args[len(args)-1]
				if ops[op] {
					if v, ok := sectionValue(sc, val); ok {
						val = v
					}
					if err := vacuous(op, val); err != nil {
						return fmt.Errorf("line %d: %s: %v", l.N, l.Raw, err)
					}
				}
			}
		}
	}
	if asserts == 0 {
		return fmt.Errorf("%d steps and no assertion (expect, wait EXPECTATION, frame-is): it is green whatever the editor does", len(sc.Lines))
	}
	return nil
}

// sectionValue is the text of "@name" (as run.text reads it).
func sectionValue(sc *Scenario, v string) (string, bool) {
	if len(v) == 0 || v[0] != '@' {
		return v, true
	}
	s, ok := sc.Sections[v]
	return s, ok
}
