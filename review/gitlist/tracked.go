package gitlist

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// Tracked returns every path the index holds (git ls-files --cached),
// relative to Top, slash-separated, sorted, each once (an unmerged path's
// stages are one entry). A submodule is its own path. Output past
// MaxOutput is an error, never a partial list: a caller that hides what
// is not tracked must not be told a tracked file is untracked.
func (l *Lister) Tracked(ctx context.Context) ([]string, error) {
	// A copy of the index, as List: ls-files expands a sparse index and
	// would write (index.go).
	ctx, remove, err := l.withPrivateIndex(ctx)
	if err != nil {
		return nil, err
	}
	defer remove()
	var out []string
	res, err := l.r.run(ctx, call{name: "git ls-files", args: []string{"ls-files", "-z", "--cached"}}, func(t *tokens) error {
		for {
			p, err := t.next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			if p != "" {
				out = append(out, p)
			}
		}
	})
	if err == nil && res.over {
		err = &Error{Kind: BadOutput, Call: "git ls-files", Detail: "output over the cap"}
	}
	if err != nil {
		return nil, err
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// NameKey returns how this working tree's disk tells names apart, as the
// review compares them (nameKey: full Unicode case folding where
// core.ignorecase is set, then NFC where core.precomposeunicode is set or
// on a Mac's disk), for a caller matching names from the disk against
// names from git (one rule, not a second copy). nil: the disk tells every
// byte apart. One git config call.
func (l *Lister) NameKey(ctx context.Context) (func(string) string, error) {
	c, err := l.config(ctx)
	if err != nil {
		return nil, err
	}
	key := nameKey(c)
	if key == nil {
		return nil, nil
	}
	fold := c.ignorecase
	return func(p string) string {
		for i := 0; i < len(p); i++ {
			if p[i] >= utf8.RuneSelf {
				return key(p)
			}
		}
		if fold { // ASCII: full case folding is lower-casing; NFC changes nothing
			return strings.ToLower(p)
		}
		return p
	}, nil
}
