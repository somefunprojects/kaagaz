package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/tourcheck"
	"github.com/somefunprojects/kaagaz/wire"
)

// checks are what the control asks of a request before it opens anything:
// a reference resolved (resolve: the root's confinement after symlinks,
// the workspace's one name for the file, the lines), and the refusals Show
// and Comment say. A Control's run with its workspace (checks); a Checker's
// run with none (an embedded editor with no file open), so that a request
// the control would refuse is refused in the same words and makes no
// workspace. Every check may ask the disk: never on a UI goroutine.
type checks struct {
	resolve func(context.Context, wire.Ref) wire.Resolved
	read    func(ctx context.Context, name string, max int64) []byte // a workspace file's text, if at most max bytes (readText)
	buffer  func(wire.Resolved) wire.Resolved                        // an open buffer's lines (bufferLines); identity with none
	short   func(wire.Ref) string                                    // a reference as a person reads it (shortRef)
}

func (c *Control) checks() checks {
	return checks{resolve: c.resolve, read: c.readText, buffer: c.bufferLines, short: c.shortRef}
}

// showShape refuses a ShowRequest by its kind and options alone, as Show
// does first: an unknown kind, text of anything but the review, a page
// before the first.
func showShape(r wire.ShowRequest) error {
	switch r.Kind {
	case wire.ShowFile, wire.ShowRefs, wire.ShowReview, wire.ShowTour, wire.ShowReviewPlaces, wire.ShowReviewOrder:
	default:
		return wire.Errorf(wire.CodeUnsupported, "views of kind %q are not built", display.Safe(string(r.Kind)))
	}
	if r.AsText {
		if r.Kind != wire.ShowReview {
			return wire.Errorf(wire.CodeBadRequest, "only the review is given as text")
		}
		if r.Page < 0 {
			return wire.Errorf(wire.CodeBadRequest, "page %d: pages count from 1", r.Page)
		}
	}
	return nil
}

// filesShape refuses a FilesRequest by what it asks, as Files does first.
func filesShape(r wire.FilesRequest) error {
	switch r.Do {
	case "save-all", "discard-all":
		return nil
	}
	return wire.Errorf(wire.CodeBadRequest, "files: %q is neither save-all nor discard-all", r.Do)
}

// showFile is Show's answer for a ShowFile before the file is read: its
// path and lines, or the control's refusal.
func (k checks) showFile(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
	res := k.buffer(k.resolve(ctx, r.Ref))
	if err := ctx.Err(); err != nil {
		return wire.ViewInfo{}, wire.Errorf(wire.CodeBusy, "Timed out checking reference (%v)", err)
	}
	if err := asErr(res); err != nil {
		return wire.ViewInfo{}, err
	}
	return wire.ViewInfo{ID: r.ID, Kind: wire.ShowFile, Path: res.Path, Lines: res.Lines, Note: res.Detail}, nil
}

// showRefs is Show's answer for a ShowRefs (refs and more: gather's)
// before anything is shown: no references (a note, not an error), one (its
// file, as dt open shows it), several (a multibuffer of xs), or the
// control's refusal.
func (k checks) showRefs(ctx context.Context, r wire.ShowRequest, refs []wire.Ref, more bool) (info wire.ViewInfo, xs []mbExcerpt, multi bool, err error) {
	if len(refs) == 0 {
		// nothing to show, as before R62: not an error (a text an
		// agent wrote may name no line), and it takes nothing away
		return wire.ViewInfo{ID: r.ID, Kind: wire.ShowRefs, Note: "no PATH:LINE references found"}, nil, false, nil
	}
	if more {
		return wire.ViewInfo{}, nil, false, wire.Errorf(wire.CodeBadRequest, "Too many references (limit %d) — ask for fewer", wire.MaxRefs)
	}
	info = wire.ViewInfo{ID: r.ID, Kind: wire.ShowRefs}
	fromText := len(r.Refs) // refs[fromText:] were found in r.Text
	seen := map[string]bool{}
	for i, x := range refs {
		if err := ctx.Err(); err != nil {
			// resolving reads the disk: a slow store ends here, not
			// after every reference was read
			return wire.ViewInfo{}, nil, false, wire.Errorf(wire.CodeBusy, "Timed out checking references (%v)", err)
		}
		res := k.resolve(ctx, x)
		if err := ctx.Err(); err != nil {
			return wire.ViewInfo{}, nil, false, wire.Errorf(wire.CodeBusy, "Timed out checking references (%v)", err)
		}
		if res.State == wire.Found {
			// prose repeats itself: one line named again in a text, in
			// any spelling, is one reference (as an exact repeat is to
			// wire.ExtractRefs); a list given as Refs is the caller's
			// own, and a repeat within it is an error (excerpts)
			key := wire.Ref{Path: res.Path, Lines: res.Lines}.String()
			if seen[key] && i >= fromText {
				continue
			}
			seen[key] = true
		}
		info.Refs = append(info.Refs, res)
	}
	if len(info.Refs) <= 1 {
		// one reference: its file, as dt open shows it
		info.Refs[0] = k.buffer(info.Refs[0])
		res := info.Refs[0]
		if err := asErr(res); err != nil {
			return info, nil, false, err
		}
		info.Path, info.Lines, info.Note = res.Path, res.Lines, res.Detail
		return info, nil, false, nil
	}
	if xs, err = excerptsOf(info.Refs, k.short); err != nil {
		return wire.ViewInfo{}, nil, false, err
	}
	for i := range xs {
		xs[i].hit = r.Hits // grouped (results.go)
	}
	if r.Hits && k.read != nil {
		classHits(ctx, xs, r.Cols, r.Width, k.read) // one per ref: a failed ref refused them all (excerptsOf)
	}
	info.Note = fmt.Sprintf("%d references shown in a multibuffer", len(xs))
	return info, xs, true, nil
}

// showTour is Show's answer for a ShowTour before anything is shown: the
// stops as excerpts, or the refusal of the whole tour (design 22 §3,
// promise 3: never a tour shown in part). Both the tour limits (CheckTour)
// and per-stop checks (up to wire.MaxRefs stops: found, lines all there,
// no overlap) run so every reason is reported in one refusal. A tour is a
// multibuffer even with one stop.
func (k checks) showTour(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, []mbExcerpt, error) {
	tour := r.Tour
	if k.short != nil && len(tour) > 0 {
		tour = append([]wire.TourPart(nil), tour...)
		for i, p := range tour {
			if p.Stop != nil && p.Stop.Path != "" {
				s := *p.Stop
				s.Path = k.short(wire.Ref{Path: s.Path})
				tour[i].Stop = &s
			}
		}
	}
	limitPs := wire.CheckTour(r.Title, tour)
	for i, p := range limitPs {
		limitPs[i] = display.SafeLine(p)
	}

	info := wire.ViewInfo{ID: r.ID, Kind: wire.ShowTour}
	stops, cutAt := tourcheck.CutStops(wire.TourStops(r.Tour))
	checkedStops := make([]wire.Ref, 0, len(stops))
	resolved := make([]wire.Resolved, 0, len(stops))
	for _, x := range stops {
		if err := ctx.Err(); err != nil {
			return wire.ViewInfo{}, nil, wire.Errorf(wire.CodeBusy, "Timed out checking the stops (%v)", err)
		}
		if x.Path == "" || (x.Lines != nil && (x.Lines.From < 1 || x.Lines.To < x.Lines.From)) {
			// CheckTour already reported the missing path or invalid range;
			// refShape would reject before touching the filesystem and repeat it.
			continue
		}
		res := k.resolve(ctx, x)
		if err := ctx.Err(); err != nil {
			return wire.ViewInfo{}, nil, wire.Errorf(wire.CodeBusy, "Timed out checking the stops (%v)", err)
		}
		if x.Lines == nil {
			// CheckTour already reported missing lines; only keep a distinct
			// path failure (missing/outside/refused), never a false overlap.
			if res.State != wire.Found {
				checkedStops = append(checkedStops, x)
				resolved = append(resolved, res)
			}
			continue
		}
		checkedStops = append(checkedStops, x)
		resolved = append(resolved, res)
	}
	ok, stopPs, stopCode := tourcheck.CheckStops(checkedStops, resolved, k.short)
	info.Refs = resolved
	if len(limitPs) == 0 {
		xs, err := excerptsFromChecked(len(resolved), ok, stopPs, stopCode, "stops")
		if err != nil {
			return wire.ViewInfo{}, nil, err
		}
		info.Note = fmt.Sprintf("a tour of %d stop(s) shown", len(xs))
		return info, xs, nil
	}
	all := make(wire.TourProblems, 0, len(limitPs)+len(stopPs))
	all = append(all, limitPs...)
	all = append(all, stopPs...)
	return wire.ViewInfo{}, nil, &wire.Error{Code: wire.CodeBadRequest, Msg: display.Safe(tourcheck.FormatRefusal(all, cutAt))}
}

// comment is Comment's refusals before the file is loaded: the body
// trimmed and the reference resolved, or why not.
func (k checks) comment(ctx context.Context, r wire.CommentRequest) (string, wire.Resolved, error) {
	body := strings.TrimSpace(r.Body)
	if body == "" {
		return "", wire.Resolved{}, wire.Errorf(wire.CodeBadRequest, "the comment is empty")
	}
	if len(body) > 64<<10 {
		return "", wire.Resolved{}, wire.Errorf(wire.CodeBadRequest, "the comment is longer than 64 KiB")
	}
	if r.Ref.Lines == nil {
		return "", wire.Resolved{}, wire.Errorf(wire.CodeBadRequest, "a comment needs lines: PATH:LINE or PATH:LINE-LINE")
	}
	res := k.resolve(ctx, r.Ref)
	if err := ctx.Err(); err != nil {
		return "", wire.Resolved{}, err
	}
	if err := asErr(res); err != nil {
		return "", wire.Resolved{}, err
	}
	return body, res, nil
}

// CheckShow is the control's first check of a show request (showShape):
// the kinds and options it takes. embed asks it of the review asked with no
// file open, which the control does not answer itself (lateControl).
func CheckShow(r wire.ShowRequest) error { return showShape(r) }
