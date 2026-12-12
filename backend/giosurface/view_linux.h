// The X11 half of an embedded view (view_linux.go is the Go side).
#include <stdint.h>
#include <X11/Xlib.h>

#define DTX_HOST_PRESS 1000 // dtx_next_event: a press in a parent outside its views

int dtx_init(void);
int dtx_hears_presses(void);
void dtx_arm(uint64_t id, Window parent);
void dtx_disarm(uint64_t id);
int dtx_watch_parent(Window parent);
int dtx_next_event(int timeout_ms, int *type, Window *win, int *detail, int *mode);
void dtx_place(Window w, int x, int y, int wd, int ht);
void dtx_map(Window w, int on);
int dtx_viewable(Window w);
int dtx_parent_active(Window parent);
int dtx_active_unowned(void);
int dtx_window_active(Window parent);
int dtx_has_focus(Window w);
void dtx_give(Window w, Window parent);
int dtx_keys_of(uint64_t id, int on);
int dtx_close_of(uint64_t id);
void dtx_drop_gio(uint64_t id);
void dtx_forget(uint64_t id);
int dtx_hold(uint64_t id, int on);
int dtx_settle(uint64_t id);
int dtx_take(Window w, Window parent);
int dtx_errors(void);
