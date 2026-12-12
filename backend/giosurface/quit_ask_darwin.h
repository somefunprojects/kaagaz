// The person's quit, asked before it begins (quit_ask_darwin.m, R85). Main thread.

void dtq_ask_observe(void); // once, before app.Main: Gio's delegate answers applicationShouldTerminate:
void dtq_send_queued(void);  // main thread: AppKit's queued events from before the quit sent, the later ones kept
