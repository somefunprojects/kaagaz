//go:build linux && !android

// The X11 half of an embedded view. Gio (v0.10.3, app/os_x11.go) makes a
// top-level window on its own Display connection and maps it at once,
// inside window creation, before it reports the window (X11ViewEvent). Two
// Xlib functions are therefore defined here, in the executable, so that
// the link resolves Gio's calls to them (ELF interposition; the real ones
// are reached with dlsym(RTLD_NEXT)). GLFW loads libX11 with dlopen and
// calls through its own pointers, so the host is never affected.
//
//   - XOpenDisplay, XCreateWindow, XMapWindow: while a view is being created
//     (armed), a display opened then is a candidate for Gio's, and the first
//     top-level window created on it is Gio's new window: it is created
//     inside the host's window instead of at the root (see XCreateWindow).
//     When that window, and only it, is mapped, it stays unmapped instead,
//     with key events deselected, and is handed to Go. It is never a
//     top-level and never shown at the root. Windows of any other
//     connection (a host or library that links libX11 the ordinary way) are
//     left alone, armed or not.
//   - XCloseDisplay: a Gio display stops being one (its address can be
//     reused), and nothing may touch it any more (see gios).
//   - XFilterEvent: Gio calls it on every event before handling it, and
//     skips the event when it returns True. For an embedded window it is
//     the view's key hook (keys decided before Gio's input method sees
//     them; taken keys sent to the host's window) and its focus filter.
//
// The host's own connection (host below) moves, maps and focuses Gio's
// window: window ids are global to the server.
#define _GNU_SOURCE
#include <dlfcn.h>
#include <poll.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include <X11/Xlib.h>
#include <X11/Xlibint.h>
#include <X11/Xutil.h>
#include <X11/extensions/XInput2.h>
#include <xkbcommon/xkbcommon.h>

#include "view_linux.h"
#include "_cgo_export.h"

static Display *host;
static int xi_opcode; // XInputExtension's major opcode on host; 0: no XInput 2.2 (no host presses)
static XErrorHandler prev_handler;
static int host_errors;
static int gio_errors;

static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;

// grow makes room for one more element in a list of n elements of size sz
// with capacity *cap (no fixed limits: a full table would fail silently).
static void *grow(void *p, int n, int *cap, size_t sz) {
	if (n < *cap)
		return p;
	int c = *cap ? *cap * 2 : 8;
	void *q = realloc(p, (size_t)c * sz);
	if (!q)
		abort(); // out of memory: nothing sensible is left to do
	*cap = c;
	return q;
}

// The armed creation: the view whose Gio window is being made, and the
// thread making it. Gio makes its window inside the first Window.Event, on
// the goroutine that calls it; view_linux.go locks that goroutine to its
// thread and arms there. Only a display opened on that thread while armed
// is Gio's: a library of the process that opens its own display on another
// thread meanwhile is left alone.
static uint64_t arm_id;
static pthread_t arm_thread;
static Window arm_parent;
static Display **arm_dpys; // displays opened on the armed thread while armed
static int narm_dpys, carm_dpys;
static Display *arm_dpy; // the one on which the window was created
static Window arm_win;
static int arm_inside; // arm_win was created inside arm_parent

// The embedded windows, for the event filter. An entry is the view's (id,
// unique for the process) and is found by Go by that id, by the filter by
// the event's window and display. It goes when the view ends (dtx_forget,
// from the view's one end in view_linux.go, whatever ended it) or when Gio
// closes the display (XCloseDisplay), whichever comes first: X window ids
// are reused (a new connection gets the resource range of a closed one), so
// an entry that outlived its view would be found for a new one.
// Focus (see filter):
//   hold     the view is first responder (view_linux.go, firstOf): a
//            FocusOut to an ancestor (the host's window) is held back from
//            Gio until Go has decided whether the view takes the focus back
//   hidden   such a FocusOut is being held; Go is told (dtxGoHeld), which
//            gives it to Gio or takes the focus back, from the X focus as it
//            is then: a held FocusOut always has someone to release it
//   told     Gio's last word on the focus (1: it was told FocusIn)
//   pass     Go decided the view lost the keyboard: the FocusOut on its way
//            is not held
static struct live {
	uint64_t id;
	Window view, parent;
	Display *dpy; // Gio's display
	int hold, hidden, told, pass;
} *lives;
static int nlives, clives;

// Windows ever embedded: an X error about one of them, on any connection,
// is never fatal (the global handler, best effort; see quiet). One word per
// view ever made.
static Window *known;
static int nknown, cknown;

// Gio's event mask (os_x11.go, newX11Window), without and with the keys.
#define GIO_MASK (ExposureMask | FocusChangeMask | ButtonPressMask | ButtonReleaseMask | \
		  PointerMotionMask | StructureNotifyMask)

static int is_known(Window w) {
	int r = 0;
	pthread_mutex_lock(&mu);
	for (int i = 0; i < nknown; i++)
		if (known[i] == w)
			r = 1;
	pthread_mutex_unlock(&mu);
	return r;
}

static struct live *live_of(uint64_t id) { // mu held
	for (int i = 0; i < nlives; i++)
		if (lives[i].id == id)
			return &lives[i];
	return NULL;
}

// live_at: the entry of an event's window on Gio's display d. mu held.
static struct live *live_at(Display *d, Window view) {
	for (int i = 0; d && i < nlives; i++)
		if (lives[i].view == view && lives[i].dpy == d)
			return &lives[i];
	return NULL;
}

static void drop(int i) { lives[i] = lives[--nlives]; } // mu held

// Gio's displays, for calls from outside Gio's thread (postMain's: the key
// selection, the close request). Go never holds a Gio Display*: it names
// the view by id, and the display is found here, under gmu, held for the
// whole Xlib call. Gio's XCloseDisplay takes the entry out under gmu before
// the display is freed: Gio delivers the invalid ViewEvent that tells Go
// the window is gone only after it has closed its display (os_x11.go,
// shutdown then destroy), so anything Go remembered would be freed memory
// by then (Linux fix 9). Lock order: gmu before Xlib's display lock; gmu
// and mu are never held together.
static pthread_mutex_t gmu = PTHREAD_MUTEX_INITIALIZER;
static struct gio {
	uint64_t id;
	Display *dpy;
	Window view;
} *gios;
static int ngios, cgios;

static struct gio *gio_of(uint64_t id) { // gmu held
	for (int i = 0; i < ngios; i++)
		if (gios[i].id == id)
			return &gios[i];
	return NULL;
}

void dtx_drop_gio(uint64_t id) {
	pthread_mutex_lock(&gmu);
	for (int i = 0; i < ngios;)
		if (gios[i].id == id)
			gios[i] = gios[--ngios];
		else
			i++;
	pthread_mutex_unlock(&gmu);
}

// X errors are never fatal on the host connection or on the display of an
// embedded Gio window. The host can destroy its window at any moment, with
// ours inside or while ours is being made: then requests on both
// connections (ours, and Gio's, which installs no error handler) fail with
// BadWindow, BadGC, BadDrawable and the like, and Xlib's default handler
// would exit the process. The view ends through DestroyNotify instead.
//
// The guarantee is per connection, not the process-wide handler: before it
// calls the handler, Xlib converts each error with the display's own
// wire-to-error function for its code (XESetWireToError), and one that
// returns False ends the error there, synchronous (a reply's) or not. The
// handler is process-wide and anyone may replace it: GLFW 3.4 swaps it
// around some of its calls and puts back what it found, which is Xlib's
// default if a first view was made inside such a bracket.
static Bool swallow(Display *d, XErrorEvent *he, xError *we) {
	(void)he;
	(void)we;
	__atomic_add_fetch(d == host ? &host_errors : &gio_errors, 1, __ATOMIC_SEQ_CST);
	return False;
}

static void quiet(Display *d) {
	for (int code = 1; code < 256; code++)
		XESetWireToError(d, code, swallow);
}

static int on_error(Display *d, XErrorEvent *e) {
	if (is_known(e->resourceid))
		return 0;
	return prev_handler ? prev_handler(d, e) : 0;
}

// select_presses has the host connection hear every button press of the
// person (XI_RawButtonPress on the root): not exclusive (GLFW keeps its own
// ButtonPress selection on its window; any number of clients may select raw
// events), and from XInput 2.1 on delivered whatever grab is active (a
// window manager's click-to-focus grab included). Read on the same
// connection, in the server's order, as the parents' FocusIn and FocusOut:
// a press that activates the window comes before the FocusIn it causes.
static void select_presses(void) {
	int ev, err, major = 2, minor = 2;
	if (!XQueryExtension(host, "XInputExtension", &xi_opcode, &ev, &err)) {
		xi_opcode = 0;
		return;
	}
	if (XIQueryVersion(host, &major, &minor) != Success || major < 2 || (major == 2 && minor < 2)) {
		xi_opcode = 0;
		return;
	}
	unsigned char bits[XIMaskLen(XI_LASTEVENT)];
	memset(bits, 0, sizeof bits);
	XISetMask(bits, XI_RawButtonPress);
	XIEventMask m = {.deviceid = XIAllMasterDevices, .mask_len = sizeof bits, .mask = bits};
	XISelectEvents(host, DefaultRootWindow(host), &m, 1);
	XFlush(host);
}

int dtx_init(void) {
	XInitThreads();
	host = XOpenDisplay(NULL);
	if (!host)
		return 0;
	quiet(host);
	prev_handler = XSetErrorHandler(on_error);
	select_presses();
	return 1;
}

int dtx_hears_presses(void) { return xi_opcode != 0; }

int dtx_errors(void) { return __atomic_load_n(&host_errors, __ATOMIC_SEQ_CST); }

static void clear_arm(void) {
	arm_id = 0;
	arm_parent = 0;
	narm_dpys = 0;
	arm_dpy = NULL;
	arm_win = 0;
	arm_inside = 0;
}

static int armed_here(void) { return arm_id && pthread_equal(arm_thread, pthread_self()); }

// dtx_arm: on the thread that will make Gio's window (the caller's).
void dtx_arm(uint64_t id, Window parent) {
	pthread_mutex_lock(&mu);
	clear_arm();
	arm_id = id;
	arm_thread = pthread_self();
	arm_parent = parent;
	pthread_mutex_unlock(&mu);
}

void dtx_disarm(uint64_t id) {
	pthread_mutex_lock(&mu);
	if (arm_id == id)
		clear_arm();
	pthread_mutex_unlock(&mu);
}

Display *XOpenDisplay(const char *name) {
	static Display *(*fn)(const char *);
	if (!fn)
		fn = (Display * (*)(const char *)) dlsym(RTLD_NEXT, "XOpenDisplay");
	Display *d = fn(name);
	pthread_mutex_lock(&mu);
	int gio = d && armed_here();
	if (gio) {
		arm_dpys = grow(arm_dpys, narm_dpys, &carm_dpys, sizeof *arm_dpys);
		arm_dpys[narm_dpys++] = d;
	}
	pthread_mutex_unlock(&mu);
	if (gio)
		quiet(d); // Gio's: from now until it is closed, no X error on it is fatal
	return d;
}

int XCloseDisplay(Display *d) {
	static int (*fn)(Display *);
	if (!fn)
		fn = (int (*)(Display *))dlsym(RTLD_NEXT, "XCloseDisplay");
	// Before it goes: nothing may call Xlib on it any more. A call holding
	// gmu (dtx_keys_of, dtx_close_of) finishes first.
	pthread_mutex_lock(&gmu);
	for (int i = 0; i < ngios;)
		if (gios[i].dpy == d)
			gios[i] = gios[--ngios];
		else
			i++;
	pthread_mutex_unlock(&gmu);
	// Nor put an event back on it.
	pthread_mutex_lock(&mu);
	for (int i = 0; i < nlives;)
		if (lives[i].dpy == d)
			drop(i);
		else
			i++;
	for (int i = 0; i < narm_dpys; i++)
		if (arm_dpys[i] == d)
			arm_dpys[i] = NULL;
	if (arm_dpy == d) {
		arm_dpy = NULL;
		arm_win = 0;
	}
	pthread_mutex_unlock(&mu);
	return fn(d);
}

Window XCreateWindow(Display *d, Window parent, int x, int y, unsigned int w, unsigned int h,
		     unsigned int border, int depth, unsigned int class, Visual *visual,
		     unsigned long mask, XSetWindowAttributes *attrs) {
	static Window (*fn)(Display *, Window, int, int, unsigned int, unsigned int, unsigned int,
			    int, unsigned int, Visual *, unsigned long, XSetWindowAttributes *);
	if (!fn)
		fn = (Window(*)(Display *, Window, int, int, unsigned int, unsigned int, unsigned int,
				int, unsigned int, Visual *, unsigned long,
				XSetWindowAttributes *))dlsym(RTLD_NEXT, "XCreateWindow");
	pthread_mutex_lock(&mu);
	Window into = 0;
	if (armed_here() && !arm_win && parent == DefaultRootWindow(d)) {
		for (int i = 0; i < narm_dpys; i++)
			if (arm_dpys[i] == d)
				into = arm_parent;
	}
	pthread_mutex_unlock(&mu);
	if (!into)
		return fn(d, parent, x, y, w, h, border, depth, class, visual, mask, attrs);
	// Gio's window is made inside the host's window, never at the root: a
	// top-level, even one never mapped there, is seen by the window manager
	// (CreateNotify on the root), and wlroots' X window manager (sway's
	// XWayland) then selects focus events on it and puts the X focus back on
	// the window it activated whenever the view takes it. Gio asks for the
	// root's visual and depth (CopyFromParent): kept, with a colormap and a
	// border of that visual when the host's window has another one.
	XWindowAttributes pa;
	int ok = XGetWindowAttributes(d, into, &pa);
	Window win;
	if (!ok) {
		// The host's window is gone: made at the root as Gio asked; the
		// capture finds it outside the parent and ends the view.
		win = fn(d, parent, x, y, w, h, border, depth, class, visual, mask, attrs);
	} else if (pa.visual == DefaultVisual(d, DefaultScreen(d)) && pa.depth == DefaultDepth(d, DefaultScreen(d))) {
		win = fn(d, into, 0, 0, w, h, border, depth, class, visual, mask, attrs);
	} else {
		XSetWindowAttributes a = *attrs;
		a.colormap = DefaultColormap(d, DefaultScreen(d));
		a.border_pixel = 0;
		win = fn(d, into, 0, 0, w, h, border, DefaultDepth(d, DefaultScreen(d)), class,
			 DefaultVisual(d, DefaultScreen(d)), mask | CWColormap | CWBorderPixel, &a);
	}
	pthread_mutex_lock(&mu);
	if (armed_here() && arm_parent == into) {
		arm_dpy = d;
		arm_win = win;
		arm_inside = ok;
	}
	pthread_mutex_unlock(&mu);
	return win;
}

static int real_map(Display *d, Window w) {
	static int (*fn)(Display *, Window);
	if (!fn)
		fn = (int (*)(Display *, Window))dlsym(RTLD_NEXT, "XMapWindow");
	return fn(d, w);
}

int XMapWindow(Display *d, Window w) {
	pthread_mutex_lock(&mu);
	uint64_t id = 0;
	Window parent = 0;
	int inside = 0;
	if (arm_id && arm_dpy == d && arm_win == w) {
		id = arm_id;
		parent = arm_parent;
		inside = arm_inside;
		clear_arm();
		known = grow(known, nknown, &cknown, sizeof *known);
		known[nknown++] = w;
		// No entry may answer for this window and display but this one.
		for (int i = 0; i < nlives;)
			if (lives[i].view == w && lives[i].dpy == d)
				drop(i);
			else
				i++;
		lives = grow(lives, nlives, &clives, sizeof *lives);
		memset(&lives[nlives], 0, sizeof *lives);
		lives[nlives].id = id;
		lives[nlives].view = w;
		lives[nlives].parent = parent;
		lives[nlives].dpy = d;
		nlives++;
	}
	pthread_mutex_unlock(&mu);
	if (!id)
		return real_map(d, w);
	pthread_mutex_lock(&gmu);
	for (int i = 0; i < ngios;)
		if (gios[i].id == id || gios[i].dpy == d)
			gios[i] = gios[--ngios];
		else
			i++;
	gios = grow(gios, ngios, &cgios, sizeof *gios);
	gios[ngios].id = id;
	gios[ngios].dpy = d;
	gios[ngios].view = w;
	ngios++;
	pthread_mutex_unlock(&gmu);
	// The view starts without the keyboard: see keys.
	XSelectInput(d, w, GIO_MASK);
	if (!inside)
		XReparentWindow(d, w, parent, 0, 0);
	// The host may have destroyed its window since: then the window is
	// still a top-level (made at the root, the reparent failed: errors
	// swallow ignores), which must never be shown.
	XSync(d, False);
	Window root, now = 0, *kids = NULL;
	unsigned int n;
	if (XQueryTree(d, w, &root, &now, &kids, &n) && kids)
		XFree(kids);
	dtxGoCaptured(id, w, now == parent);
	return 1;
}

// parent_of: the host's window and the view's id for an event on an
// embedded window; 0 for any other window.
static Window parent_of(XEvent *ev, uint64_t *id) {
	Window p = 0;
	pthread_mutex_lock(&mu);
	struct live *l = live_at(ev->xany.display, ev->xany.window);
	if (l) {
		p = l->parent;
		*id = l->id;
	}
	pthread_mutex_unlock(&mu);
	return p;
}

void dtx_forget(uint64_t id) {
	pthread_mutex_lock(&mu);
	for (int i = 0; i < nlives;)
		if (lives[i].id == id)
			drop(i);
		else
			i++;
	pthread_mutex_unlock(&mu);
}


// Gio's display from another thread. Gio's loop reads its events with
// XPending and, when none are queued, sleeps in poll on the display's
// socket. Any Xlib call on that display from another thread that flushes
// (here: dtx_keys_of from postMain, release's XPutBackEvent, dtx_close_of) also
// reads what is waiting on the socket into the display's queue (XCB's
// _XFlush ends with _XEventsQueued(QueuedAfterReading)): a key already sent
// would then sit in the queue, the socket empty, Gio asleep, HostKey never
// asked, until something else woke Gio (Linux fix 8). Every such call is
// therefore followed by a wake of Gio's loop (Go: wakeGio), which reads the
// queue before it sleeps again.
//
// keys selects key events on Gio's window, on Gio's connection (an
// event mask is per client), or not. X sends a key to the window under the
// pointer when that window lies inside the focus window: with the host's
// window focused and the pointer over the view, Gio would get the keys.
// Without the selection they go up to the host's window. The change is in
// effect at the server when this returns (a round trip, not a flush): the
// caller moves the focus next, on another connection, and the server may
// handle that and a key before a request merely sent on this one. Flushed
// only, the 66-view test lost view 1's first press to the host's window
// (its release, after the selection, reached Gio: Linux fix 8).
static void keys(Display *gio, Window w, int on) {
	long mask = GIO_MASK;
	if (on)
		mask |= KeyPressMask | KeyReleaseMask;
	XSelectInput(gio, w, mask);
	XSync(gio, False);
}

// dtx_keys_of: keys, on view id's Gio window, from outside Gio's thread.
// 0: Gio has closed (or is closing) its display; nothing was done.
int dtx_keys_of(uint64_t id, int on) {
	pthread_mutex_lock(&gmu);
	struct gio *g = gio_of(id);
	if (g)
		keys(g->dpy, g->view, on);
	pthread_mutex_unlock(&gmu);
	return g != NULL;
}

// release gives Gio a FocusOut that is being held, or, if none is held yet
// while Gio believes it has the focus, lets the one on its way through.
// Returns 1 when an event was put back (the caller wakes Gio). mu held.
static int release(struct live *l) {
	if (l->hidden) {
		l->hidden = 0;
		if (!l->dpy)
			return 0;
		XEvent ev;
		memset(&ev, 0, sizeof ev);
		ev.xfocus.type = FocusOut;
		ev.xfocus.send_event = True; // ours: filter passes it
		ev.xfocus.display = l->dpy;
		ev.xfocus.window = l->view;
		ev.xfocus.mode = NotifyNormal;
		ev.xfocus.detail = NotifyAncestor;
		XPutBackEvent(l->dpy, &ev);
		return 1;
	}
	if (l->told)
		l->pass = 1;
	return 0;
}

// dtx_hold: the view became first responder (on) or stopped being it (off:
// Gio is told the focus is gone if it was held back). Returns 1 when Gio
// must be woken.
int dtx_hold(uint64_t id, int on) {
	int wake = 0;
	pthread_mutex_lock(&mu);
	struct live *l = live_of(id);
	if (l) {
		l->hold = on;
		if (on)
			l->pass = 0;
		else
			wake = release(l);
	}
	pthread_mutex_unlock(&mu);
	return wake;
}

// dtx_settle: the view does not have the keyboard now (the host's window is
// not active, or the view could not take it), though it stays first
// responder: Gio is told. Returns 1 when Gio must be woken.
int dtx_settle(uint64_t id) {
	int wake = 0;
	pthread_mutex_lock(&mu);
	struct live *l = live_of(id);
	if (l)
		wake = release(l);
	pthread_mutex_unlock(&mu);
	return wake;
}

static Bool (*real_filter_fn)(XEvent *, Window);

static Bool real_filter(XEvent *ev, Window w) {
	if (!real_filter_fn)
		real_filter_fn = (Bool(*)(XEvent *, Window))dlsym(RTLD_NEXT, "XFilterEvent");
	return real_filter_fn(ev, w);
}

// focus_filter decides a focus event on an embedded window; 1 hides it from
// Gio. Gio hears the settled focus only: a view that is first responder and
// loses the X focus to the host's window (a window manager focusing the
// client window on a click in it or on its title, or answering an
// activation request) takes it back at once (view_linux.go, take), and Gio,
// the editor and the host never hear of the bounce. A FocusOut held here is
// Go's to decide (dtxGoHeld), from the X focus as it is when Go looks: what
// the host connection saw before Gio read this event (Gio busy in a frame)
// may have been decided without it.
static int focus_filter(XEvent *ev) {
	Display *d = ev->xany.display;
	Window w = ev->xany.window;
	// NotifyPointer: the focus is on an ancestor (the host's window) and the
	// pointer is in the view. Gio would take it for its own focus. Grabs do
	// not move the focus (GLFW ignores them too).
	if (!ev->xany.send_event && (ev->xfocus.detail == NotifyPointer ||
				     ev->xfocus.mode == NotifyGrab || ev->xfocus.mode == NotifyUngrab))
		return 1;
	int hide = 0, held = 0;
	uint64_t id = 0;
	pthread_mutex_lock(&mu);
	struct live *l = live_at(d, w);
	if (l && ev->type == FocusOut) {
		if (!ev->xany.send_event && l->hold && !l->pass && !l->hidden && l->told &&
		    ev->xfocus.detail == NotifyAncestor) {
			l->hidden = 1; // Go decides (dtxGoHeld; dtx_hold, dtx_settle, or a take)
			hide = held = 1;
			id = l->id;
		} else if (!ev->xany.send_event || !l->hidden) {
			l->pass = 0;
			l->told = 0;
		}
	} else if (l && ev->type == FocusIn) {
		if (l->hidden) {
			l->hidden = 0; // taken back: Gio still has it
			hide = 1;
		} else {
			l->pass = 0;
			l->told = 1;
		}
	}
	pthread_mutex_unlock(&mu);
	if (held)
		dtxGoHeld(id);
	if (hide)
		return 1;
	// The keys follow the focus (keys).
	keys(d, w, ev->type == FocusIn); // Gio's thread: its display is open
	return 0;
}

// filter decides an event on an embedded window; 1 hides it from Gio.
static int filter(XEvent *ev, Window parent, uint64_t id) {
	switch (ev->type) {
	case FocusIn:
	case FocusOut:
		return focus_filter(ev);
	case KeyPress:
	case KeyRelease: {
		XKeyEvent k = ev->xkey;
		k.state &= ~(ControlMask | Mod1Mask | Mod4Mask);
		char latin[8];
		KeySym sym = NoSymbol;
		XLookupString(&k, latin, sizeof latin, &sym, NULL);
		char chars[16] = {0};
		int n = 0;
		if (sym != NoSymbol) {
			n = xkb_keysym_to_utf8((xkb_keysym_t)sym, chars, sizeof chars);
			n = n > 0 ? n - 1 : 0; // the count includes the terminating NUL
		}
		int dec = dtxGoKey(id, ev->xkey.keycode, ev->xkey.state, chars, n,
				   (uint64_t)ev->xkey.time, ev->type == KeyRelease);
		if (dec == 2 && parent) { // to the host's window, as if it had the keyboard
			XEvent fw = *ev;
			fw.xkey.window = parent;
			fw.xkey.subwindow = None;
			XSendEvent(ev->xany.display, parent, False,
				   ev->type == KeyPress ? KeyPressMask : KeyReleaseMask, &fw);
			XFlush(ev->xany.display);
		}
		return dec != 0;
	}
	}
	return 0;
}

Bool XFilterEvent(XEvent *ev, Window w) {
	switch (ev->type) {
	case KeyPress:
	case KeyRelease:
	case FocusIn:
	case FocusOut: {
		uint64_t id = 0;
		Window parent = parent_of(ev, &id);
		if (parent && filter(ev, parent, id))
			return True;
		break;
	}
	}
	return real_filter(ev, w);
}

// ---------------------------------------------------------------- the host's connection

static Window focus_now(void);
static int inside(Window w, Window top);

// dtx_watch_parent: 0 if parent is not a window; else its focus and life
// are read from now on, and the answer says whether the X focus is in it as
// that reading starts (2: yes, 1: no): what the parent's FocusIn and
// FocusOut change from. Not whether it is active: with no window manager a
// parent is also active while nobody owns the keyboard, a state it leaves
// with no FocusOut when another client takes the focus (Linux review 8), so
// that is read from the server whenever asked (dtx_active_unowned), never
// remembered from here.
int dtx_watch_parent(Window parent) {
	XWindowAttributes a;
	XSync(host, False);
	int before = dtx_errors();
	Status ok = XGetWindowAttributes(host, parent, &a);
	XSync(host, False);
	if (!ok || dtx_errors() != before)
		return 0;
	// Not exclusive: GLFW selects its own events on its own connection.
	XSelectInput(host, parent, FocusChangeMask | StructureNotifyMask);
	XSync(host, False);
	return inside(focus_now(), parent) ? 2 : 1;
}

// is_parent: w is the host window of an embedded view. is_view_of: w is a
// view in parent. mu held.
static int is_parent(Window w) {
	for (int i = 0; w && i < nlives; i++)
		if (lives[i].parent == w)
			return 1;
	return 0;
}

static int is_view_of(Window w, Window parent) {
	for (int i = 0; w && i < nlives; i++)
		if (lives[i].view == w && lives[i].parent == parent)
			return 1;
	return 0;
}

// press_parent: where a press read now landed, by where the pointer is now
// (a raw event has no position; it is read within the server round trip
// after the press). The host window it is in, when it is in one outside
// its views; 0 when it is in a view, in another client's window, on the
// window manager's frame or on the root. Walks from the root down the
// mapped windows under the pointer (each XQueryPointer names the child of
// the window asked that holds the pointer, the one on top).
static Window press_parent(void) {
	Window w = DefaultRootWindow(host);
	for (int depth = 0; depth < 64; depth++) {
		Window root, child = None;
		int rx, ry, wx, wy;
		unsigned int mask;
		if (!XQueryPointer(host, w, &root, &child, &rx, &ry, &wx, &wy, &mask))
			return 0; // the pointer is on another screen
		pthread_mutex_lock(&mu);
		int parent = is_parent(w);
		int view = parent && is_view_of(child, w);
		pthread_mutex_unlock(&mu);
		if (parent)
			return view ? 0 : w;
		if (child == None)
			return 0;
		w = child;
	}
	return 0;
}

// dtx_next_event waits up to timeout_ms for an event on the host's
// connection (the parents' focus and structure, the person's presses) and
// reports it. A press on the host side of a parent is reported as type
// DTX_HOST_PRESS with that parent; other presses as type 0 (nothing).
int dtx_next_event(int timeout_ms, int *type, Window *win, int *detail, int *mode) {
	if (XEventsQueued(host, QueuedAfterFlush) == 0) {
		struct pollfd p = {.fd = ConnectionNumber(host), .events = POLLIN};
		poll(&p, 1, timeout_ms);
		if (XEventsQueued(host, QueuedAfterReading) == 0)
			return 0;
	}
	XEvent ev;
	XNextEvent(host, &ev);
	*type = ev.type;
	*win = ev.xany.window;
	*detail = *mode = 0;
	if (ev.type == GenericEvent) {
		*type = 0;
		*win = 0;
		XGenericEventCookie *c = &ev.xcookie;
		if (xi_opcode && c->extension == xi_opcode && XGetEventData(host, c)) {
			int button = c->evtype == XI_RawButtonPress ? ((XIRawEvent *)c->data)->detail : 0;
			XFreeEventData(host, c);
			// Not the wheel (4-7): scrolling presses nothing.
			if (button >= 1 && !(button >= 4 && button <= 7)) {
				Window p = press_parent();
				if (p) {
					*type = DTX_HOST_PRESS;
					*win = p;
				}
			}
		}
		return 1;
	}
	switch (ev.type) {
	case FocusIn:
	case FocusOut:
		*detail = ev.xfocus.detail;
		*mode = ev.xfocus.mode;
		break;
	case DestroyNotify:
		*win = ev.xdestroywindow.window;
		break;
	case MapNotify:
		*win = ev.xmap.window;
		break;
	}
	return 1;
}

void dtx_place(Window w, int x, int y, int wd, int ht) {
	XMoveResizeWindow(host, w, x, y, wd > 0 ? wd : 1, ht > 0 ? ht : 1);
	XFlush(host);
}

void dtx_map(Window w, int on) {
	if (on)
		real_map(host, w);
	else
		XUnmapWindow(host, w);
	XFlush(host);
}

int dtx_viewable(Window w) {
	XWindowAttributes a;
	if (!XGetWindowAttributes(host, w, &a))
		return 0;
	return a.map_state == IsViewable;
}

static Window focus_on(Display *d) {
	Window f;
	int revert;
	XGetInputFocus(d, &f, &revert);
	return f;
}

static Window focus_now(void) { return focus_on(host); }

static int inside_on(Display *d, Window w, Window top) {
	for (int i = 0; w && i < 64; i++) {
		if (w == top)
			return 1;
		Window root, parent, *kids = NULL;
		unsigned int n;
		if (!XQueryTree(d, w, &root, &parent, &kids, &n))
			return 0;
		if (kids)
			XFree(kids);
		if (parent == root)
			return 0;
		w = parent;
	}
	return 0;
}

static int inside(Window w, Window top) { return inside_on(host, w, top); }

static int has_wm_on(Display *d) {
	Atom a = XInternAtom(d, "_NET_SUPPORTING_WM_CHECK", False), type;
	int fmt;
	unsigned long n = 0, left;
	unsigned char *data = NULL;
	if (XGetWindowProperty(d, DefaultRootWindow(d), a, 0, 1, False, AnyPropertyType, &type,
			       &fmt, &n, &left, &data) != Success)
		return 0;
	if (data)
		XFree(data);
	return n > 0;
}

// unowned_on: nobody has the keyboard to itself (PointerRoot, None, the
// root) and no window manager gives it out.
static int unowned_on(Display *d, Window f) {
	return (f == PointerRoot || f == None || f == DefaultRootWindow(d)) && !has_wm_on(d);
}

// active_on is the one rule for "the host's window is active" (dtx_parent_active,
// dtx_window_active), asked on connection d.
static int active_on(Display *d, Window parent) {
	Window f = focus_on(d);
	if (f == PointerRoot || f == None || f == DefaultRootWindow(d))
		return !has_wm_on(d);
	return inside_on(d, f, parent);
}

// dtx_parent_active: the keyboard is in the host's window (it or one of
// its children has the focus), or, with no window manager, no window has
// it to itself (PointerRoot, None, the root: nobody has given it out, or
// the window that had it went away and the focus reverted to the root).
// Taking the focus then steals it from no other application. A window
// manager gives the focus out itself: until it gives it to the host's
// window (a FocusIn the view follows), the view waits. Taking it before
// would be undone (sway activates a window after it is mapped).
int dtx_parent_active(Window parent) { return active_on(host, parent); }

// dtx_window_active is dtx_parent_active for a host asking from its own
// thread (view_linux.go, WindowActive), on a connection of its own: an
// error there (the focus window of another client gone between two calls)
// is swallowed (quiet) and never counted against the host connection's
// checks (dtx_errors).
static Display *asker;
static pthread_mutex_t asker_mu = PTHREAD_MUTEX_INITIALIZER;

int dtx_window_active(Window parent) {
	pthread_mutex_lock(&asker_mu);
	if (!asker) {
		asker = XOpenDisplay(NULL);
		if (asker)
			quiet(asker);
	}
	int r = asker ? active_on(asker, parent) : 0;
	pthread_mutex_unlock(&asker_mu);
	return r;
}

// dtx_active_unowned: with no window manager, nobody has the keyboard to
// itself now (PointerRoot, None, the root), so every host window is active
// (dtx_parent_active) and became so without a FocusIn of its own: a focus
// that reverts there, or is set there, tells the host's window nothing
// (only NotifyPointer events, which follow the pointer, not the keyboard).
// Read from the server as it is, never from events seen before.
int dtx_active_unowned(void) { return unowned_on(host, focus_now()); }

int dtx_has_focus(Window w) { return focus_now() == w; }

// dtx_give: if the view w has the focus, it goes to the host's window
// parent; one step for the server (see dtx_take), so a focus that moved on
// to another window meanwhile is left there.
void dtx_give(Window w, Window parent) {
	XGrabServer(host);
	if (focus_now() == w)
		XSetInputFocus(host, parent, RevertToParent, CurrentTime);
	XUngrabServer(host);
	XSync(host, False); // done when it returns: the caller turns the view's keys off after it
}

// dtx_take gives the view w the focus if it may have it: it can be seen and
// the keyboard is in the host's window (dtx_parent_active). The check and
// the set are one step for the server (a server grab): a focus moved by
// anyone in between would otherwise be taken from them. That, not an
// event's timestamp, is the guard here: the take answers a FocusIn (which
// has no time), the host's Focus, or a click, and a window manager that
// activates the window on that click with CurrentTime makes any click time
// stale, so the server would ignore the view's take. Returns 0: it may not
// (nothing done); 1: it has the focus (now or already); 2: it asked and does
// not have it once the server has done the request.
int dtx_take(Window w, Window parent) {
	XGrabServer(host);
	int may = 0, had = 0;
	XWindowAttributes a;
	if (XGetWindowAttributes(host, w, &a) && a.map_state == IsViewable && dtx_parent_active(parent)) {
		may = 1;
		had = focus_now() == w;
		if (!had)
			XSetInputFocus(host, w, RevertToParent, CurrentTime);
	}
	XUngrabServer(host);
	XSync(host, False);
	if (!may)
		return 0;
	if (had)
		return 1;
	return focus_now() == w ? 1 : 2;
}

// dtx_close_of asks Gio to close its window: WM_DELETE_WINDOW, put straight
// into Gio's event queue, so that it arrives even when the server has
// destroyed the window with its parent. Gio then destroys the window
// itself. The caller wakes Gio's loop. 0: Gio has closed (or is closing)
// its display already; nothing was done.
int dtx_close_of(uint64_t id) {
	pthread_mutex_lock(&gmu);
	struct gio *g = gio_of(id);
	if (!g) {
		pthread_mutex_unlock(&gmu);
		return 0;
	}
	Display *gio = g->dpy;
	Window w = g->view;
	XEvent ev;
	memset(&ev, 0, sizeof ev);
	ev.xclient.type = ClientMessage;
	ev.xclient.display = gio;
	ev.xclient.window = w;
	ev.xclient.message_type = XInternAtom(host, "WM_PROTOCOLS", False);
	ev.xclient.format = 32;
	ev.xclient.data.l[0] = XInternAtom(host, "WM_DELETE_WINDOW", False);
	ev.xclient.data.l[1] = CurrentTime;
	XPutBackEvent(gio, &ev);
	pthread_mutex_unlock(&gmu);
	return 1;
}
