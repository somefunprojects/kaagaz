// Test helper for the display self-test (build tag giosurface_display).
#include <stdint.h>

void dth_app_run(void);   // main thread; returns after dth_app_stop
void dth_app_stop(void);
int dth_screen_locked(void);

uintptr_t dth_window_new(double w, double h);
void dth_window_close(uintptr_t win);
void dth_window_resize(uintptr_t win, double w, double h);
int dth_window_count(void);
int dth_visible_windows(void);
int dth_is_key(uintptr_t win);
void dth_fake_key(uintptr_t win, int key);
void dth_fake_backing_change(uintptr_t win);
long dth_window_rc(uintptr_t ptr);     // -1: not among the app's windows
int dth_window_count_ours(void);       // without the system's (TUINSWindow)
void dth_windows_mark(void);           // the windows now, held weakly
int dth_windows_new(int ours);         // windows made since the mark (ours: without the system's)
uintptr_t dth_control_show(void);     // a plain window, shown key: retained
void dth_control_end(uintptr_t win, int drop); // closed (drop: ordered out) and dropped
uintptr_t dth_steal_key(void);   // another window becomes key; returned
void dth_give_key_back(uintptr_t win, uintptr_t other); // win key again, other closed
uintptr_t dth_first_responder(uintptr_t win);
uintptr_t dth_content_view(uintptr_t win);
void dth_host_focus(uintptr_t win);
void dth_host_keys(uintptr_t win, int *downs, int *ups, int *lastDown, int *lastUp);
void dth_view_frame(uintptr_t win, uintptr_t view, double *out);
int dth_view_hidden(uintptr_t view);
void dth_scales(uintptr_t win, uintptr_t view, double *out);
void dth_send_key(uintptr_t win, const char *chars, unsigned short code, unsigned long mods, int up);
void dth_send_click(uintptr_t win, uintptr_t view, double x, double y);
void dth_send_mouse(uintptr_t win, int kind, double x, double y); // through [NSWindow sendEvent:]
uintptr_t dth_window_cursor_host(double w, double h); // content view keeps its cursor by cursorUpdate:
void dth_warp(uintptr_t win, double x, double y);
int dth_cursor_kind(void);
void dth_host_moves(uintptr_t win, int *moves, int *drags, double *x, double *y);
void dth_host_enters(uintptr_t win, int *enters, int *exits); // its tracking areas' enters and exits
void dth_send_scroll(uintptr_t win, uintptr_t view, double x, double y, int dy);
int dth_set_marked(uintptr_t view, const char *text, int selLoc);
int dth_insert(uintptr_t view, const char *text);
void dth_caret_rect(uintptr_t view, double *r, double *vr);
char *dth_pasteboard_get(void);
void dth_pasteboard_set(const char *s);
int dth_pasteboard_only_other(void); // holds something, but no text: leave it alone
