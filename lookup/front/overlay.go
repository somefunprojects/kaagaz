package front

import (
	"context"
	"maps"
	"path/filepath"
	"slices"

	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

// Open sets or replaces a dirty Go buffer (an overlay) at version with its
// full text and forwards it if the folder's gopls is running; otherwise it
// is replayed when the folder is loaded. Paths that are not Go or module
// files are ignored. It never starts gopls.
func (fr *Front) Open(path string, version int64, text string) error {
	return fr.open(path, version, text, nil)
}

func (fr *Front) open(path string, version int64, text string, h *Handle) error {
	if !goRelevant(path) {
		return nil
	}
	if err := fr.usable(); err != nil {
		return err
	}
	var a *asker
	if h != nil {
		a = &asker{h: h}
	}
	f, abs, err := fr.routeUse(context.Background(), path, false, a)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	begin, end := f.changing()
	defer end()
	if h != nil && !h.feeds() {
		return ErrNotFed // not in gopls mode (checked under f.mu, as dropOverlays): nothing is kept
	}
	o := f.ov[abs]
	if o == nil {
		o = &overlay{}
		f.ov[abs] = o
	}
	o.version, o.text, o.by = version, text, h
	if o.fed == nil {
		o.fed = map[*Handle]bool{}
	}
	o.fed[h] = true
	cl := f.live()
	if cl == nil {
		return nil // replayed at the folder's next load
	}
	begin()
	if o.sentTo == cl {
		err = cl.DidChange(fr.ctx, abs, int(version), text)
	} else {
		err = cl.DidOpen(fr.ctx, abs, int(version), text)
	}
	if err != nil {
		// A dead gopls is dropped; the overlay stays and is replayed.
		fr.failed(f.r, cl, err)
		return nil
	}
	o.sentTo = cl // once written: the next send is a didChange
	return nil
}

// unsend forgets abs's bytes as sent (f.mu held): gopls rereads a closed
// overlay's file from disk, maybe other bytes; the next feed sends it again.
func (f *folder) unsend(abs string) {
	if rel, err := filepath.Rel(f.root, abs); err == nil {
		delete(f.sent, filepath.ToSlash(rel))
	}
}

// Close drops path's overlay (its buffer was saved or closed): gopls reads
// the file from disk again (didClose), and the overlay is not replayed.
// The overlay is found by the path Open was given (or its real path), not
// by routing: the file or its directory may be gone by now.
func (fr *Front) Close(path string) error { return fr.close(path, nil) }

// close is Close of h's overlay only (h nil: whoever fed it): another
// editor's unsaved text of the file stays in gopls.
func (fr *Front) close(path string, h *Handle) error {
	if !goRelevant(path) {
		return nil
	}
	if err := fr.usable(); err != nil {
		return err
	}
	keys := []string{filepath.Clean(path)}
	if abs, err := realFile(path); err == nil {
		keys = append(keys, abs)
	}
	var folders []*folder
	withLock(&fr.mu, func() { folders = slices.Collect(maps.Values(fr.folders)) })
	for _, f := range folders {
		withLock(&f.mu, func() {
			if !slices.ContainsFunc(keys, func(k string) bool { return f.ov[k] != nil }) {
				return
			}
			begin, end := f.changing()
			defer end()
			for _, abs := range keys {
				o := f.ov[abs]
				if o == nil {
					continue
				}
				if h != nil && o.by != h { // another's text replaced h's: h no longer feeds it
					delete(o.fed, h)
					continue
				}
				delete(f.ov, abs)
				o.lose(abs, h)
				if cl := f.live(); cl != nil && o.sentTo == cl {
					begin()
					if err := cl.DidClose(fr.ctx, abs); err != nil {
						fr.failed(f.r, cl, err)
					}
					f.unsend(abs)
				}
			}
		})
	}
	return nil
}

// changing is a change of f's overlays (f.mu held): begin, called before
// each write that changes what gopls holds, makes churn odd until end,
// which records the owners (own). A question that saw it odd, or saw it
// move during its call, counts every place as another editor's: an overlay
// may have come and gone in gopls meanwhile. No write, no move.
func (f *folder) changing() (begin, end func()) {
	on := false
	begin = func() {
		if !on {
			on = true
			f.churn.Add(1)
		}
	}
	return begin, func() {
		f.own()
		if on {
			f.churn.Add(1)
		}
	}
}

// moved: the overlays changed, or were changing, between c0 and now.
func (f *folder) moved(c0 uint64) bool { return c0%2 == 1 || f.churn.Load() != c0 }

// own records f.ov's overlays in gopls as owners (f.mu held).
func (f *folder) own() {
	m := make(map[string]owned, len(f.ov))
	for p, o := range f.ov {
		if o.sentTo != nil {
			m[p] = owned{o.by, o.sentTo}
		}
	}
	f.owners.Store(&m)
}

// others adds to into the files whose overlay in cl an editor other than h
// fed, as last recorded (own): editors of one worktree share the overlays.
func (f *folder) others(h *Handle, cl *goplsclient.Client, into map[string]bool) {
	if m := f.owners.Load(); m != nil {
		for p, o := range *m {
			if o.by != h && o.cl == cl {
				into[p] = true
			}
		}
	}
}

// lose tells every other editor that fed o's file (abs) that gopls no
// longer holds its text: its feed sends it again (Handle.Lost).
func (o *overlay) lose(abs string, by *Handle) {
	for g := range o.fed {
		if g != nil && g != by {
			withLock(&g.mu, func() {
				if !slices.Contains(g.lost, abs) {
					g.lost = append(g.lost, abs)
				}
			})
		}
	}
}
