package embed

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// ErrBookInUse: New was given an Options.Book that another Editor of this
// process holds and is not closing. Each Editor's outbox sends from its
// Book and follows the batches in it; two over one Book send to one
// session ("host") and take over each other's batches without being able
// to follow them.
var ErrBookInUse = errors.New("embed: Options.Book is held by another live Editor: give each Editor its own Book, or Close or Sleep the other Editor first")

// The Editors of this process that hold a host's Book (Options.Book), by
// the Book. As for StateDir (holders), an Editor that is closing (Close,
// Sleep) hands the Book on: a New made meanwhile waits for its release,
// which comes once its outbox has stopped writing to the Book.
var bookHolders = struct {
	sync.Mutex
	m map[*comments.Book]*holder
}{m: map[*comments.Book]*holder{}}

// claimBook takes b for e, waiting (up to wait) for an Editor that is
// closing to let go of it. ErrBookInUse: an Editor that is not closing has
// it; errHanding: the one closing did not let go in time.
func (e *Editor) claimBook(b *comments.Book, wait time.Duration) (func(), error) {
	timeout := time.After(wait)
	for {
		bookHolders.Lock()
		h := bookHolders.m[b]
		if h == nil {
			h = &holder{released: make(chan struct{}), closing: e.isClosed()}
			bookHolders.m[b] = h
			e.mu.Lock()
			e.bookHold = h
			e.mu.Unlock()
			bookHolders.Unlock()
			return func() {
				bookHolders.Lock()
				if bookHolders.m[b] == h {
					delete(bookHolders.m, b)
				}
				close(h.released)
				bookHolders.Unlock()
			}, nil
		}
		ch, closing := h.released, h.closing
		bookHolders.Unlock()
		if !closing {
			return nil, ErrBookInUse
		}
		select {
		case <-ch:
		case <-timeout:
			return nil, errHanding
		case <-e.ctx.Done():
			return nil, e.ctx.Err()
		}
	}
}

// letGoBook marks e's hold on the host's Book as closing (Close, Sleep).
func (e *Editor) letGoBook() {
	e.mu.Lock()
	h := e.bookHold
	e.mu.Unlock()
	if h == nil {
		return
	}
	bookHolders.Lock()
	h.closing = true
	bookHolders.Unlock()
}

// bk is the Book now: the host's, StateDir's, one in memory, or the
// stand-in for the host's while it is still held (standIn).
func (e *Editor) bk() *comments.Book {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.book
}

// pendingWhy is why the comments are kept in a stand-in, or "".
func (e *Editor) pendingWhy() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.standIn {
		return ""
	}
	return e.bookWhy
}

// awaitBook waits (handWait at most, off the host's thread) for the Editor
// closing before this one to let go of the host's Book, then takes it in
// place of the stand-in (adoptBook). If it is not let go in time the
// drafts stay in memory, as with any Book in memory: sending goes on from
// it, and Sleep and Close name what it holds.
func (e *Editor) awaitBook(host *comments.Book) {
	unbook, err := e.claimBook(host, handWait)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return // closing: the stand-in's drafts are said as unsent
		}
		e.mu.Lock()
		e.bookWhy = ""
		e.mu.Unlock()
		e.say([]string{"comments stay in memory only: the editor closing before this one did not let go of the session's comments in time"})
		e.cl.do(func(_ port.Host, ws *ui.Workspace) { ws.SetBookPending("") })
		return
	}
	e.mu.Lock()
	if e.bookGone { // Close's work let go of the Book before this claim
		e.mu.Unlock()
		unbook()
		return
	}
	e.unbook, e.hostBook = unbook, host
	e.mu.Unlock()
	e.adoptBook()
}

// adoptBook replaces the stand-in with the host's Book claimed meanwhile,
// once New's load has made the workspace: on the UI goroutine
// (ui.Workspace.AdoptBook), the drafts moving in once by id. A move the
// host's Book cannot write is tried again shortly; at Close, lastTake.
func (e *Editor) adoptBook() {
	select {
	case <-e.ready: // the workspace is there (makeWorkspace), or none will be
	case <-e.ctx.Done():
		return // closing: Close's lastTake moves the drafts
	}
	e.mu.Lock()
	host := e.hostBook
	e.mu.Unlock()
	// With no file open the stand-in holds no draft (a comment needs a
	// file): State is the host's Book's at once, as a host with no view
	// (no frame runs the job below) reads it; the workspace takes it at
	// its next frame or event.
	e.cl.fromBook(host)
	e.cl.do(func(_ port.Host, ws *ui.Workspace) {
		e.mu.Lock()
		host, standIn := e.hostBook, e.standIn
		e.mu.Unlock()
		if !standIn {
			return
		}
		old := e.bk()
		if err := ws.AdoptBook(host); err != nil {
			e.retryAdopt(err)
			return
		}
		e.useHost(old)
	})
}

func (e *Editor) retryAdopt(err error) {
	e.say([]string{fmt.Sprintf("comments still kept in memory: the session's comments could not take them yet (%v); trying again", err)})
	time.AfterFunc(2*time.Second, func() { // the timer's goroutine: guarded as safego.Go's are
		defer safego.Catch("embed: adopting the host's Book", e.panicked)
		if !e.isClosed() {
			e.adoptBook()
		}
	})
}

// useHost makes the claimed host's Book the Editor's and closes the
// stand-in old, whose drafts it took.
func (e *Editor) useHost(old *comments.Book) {
	e.mu.Lock()
	e.book = e.hostBook
	e.ownBook, e.standIn, e.bookWhy = false, false, ""
	e.mu.Unlock()
	old.Close()
}

// lastTake, at Close (the workspace closed, its files detached): drafts
// still in the stand-in while the host's Book is claimed move in now, so
// that a Close before the view ran adoptBook's job loses none.
func (e *Editor) lastTake() {
	e.mu.Lock()
	host, standIn := e.hostBook, e.standIn
	e.mu.Unlock()
	if host == nil || !standIn {
		return
	}
	old := e.bk()
	if _, err := host.TakeDrafts(old); err == nil {
		e.useHost(old)
	}
}
