// Every Cmd chord reaches Gio as a key press (cmdchord_darwin.m). Main thread.
#include <objc/runtime.h>

int dtv_chord_install(Class c); // 1: installed on c (or already); 0: c lacks keyDown:/doCommandBySelector:
int dtv_chord_installed(void);  // the fix is on GioView
