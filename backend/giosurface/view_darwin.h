// Native half of an embedded view (view_darwin.m). Unless said otherwise a
// function must be called on the main thread.

#include <stdint.h>

// Any thread.
void dtv_install(void);              // once: the makeKeyAndOrderFront: hook
int dtv_is_main(void);
int dtv_moves_out_installed(void);  // a move outside the first-responder view reaches the content view
int dtv_facade_installed(void);      // is Gio kept away from the host's window? (after dtv_install)
void dtv_post(uintptr_t handle);     // main thread, later: dtvGoRun(handle)
int dtv_display_ok(void);            // can a display link be made? (Gio crashes if not)
void dtv_expect(uint64_t ident);     // a Gio window made after this call belongs to view ident
void dtv_unexpect(uint64_t ident);   // ... no longer

// Main thread.
int dtv_register(uint64_t ident, uintptr_t parent); // 0: parent is not a window of this app
void dtv_set_frame(uint64_t ident, double x, double y, double w, double h);
void dtv_set_hidden(uint64_t ident, int hidden);
int dtv_focus(uint64_t ident);       // 0: refused (out of sight, or the keyboard was not given up)
int dtv_moves_keyboard(uint64_t ident); // the window is key and the view is not its first responder
int dtv_owns(uint64_t ident);         // the window is key and the view is its first responder
int dtv_in_key_event(void);          // the event being handled is a key-down
void dtv_blur(uint64_t ident);
void dtv_detach(uint64_t ident);
int dtv_live_views(void);            // GioViews taken by this code and not yet deallocated
double dtv_backing_scale(uint64_t ident); // the parent window's pixels per point, 0 if unknown
int dtv_on_screen(uint64_t ident);   // AppKit may display the view now (its window on screen, visible, not covered)
