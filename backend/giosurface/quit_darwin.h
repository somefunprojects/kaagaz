// The application's termination, heard (quit_darwin.m). Any thread.

void dtq_observe(void); // once: NSApplicationWillTerminateNotification calls dtqWillTerminate
void dtq_quit(void);        // Quit: dtqWillTerminate, from the main run loop
void dtq_take_queued(void); // main thread: AppKit's queued events from before the quit
int dtq_copy(const char *text, long len); // the general pasteboard; any thread; needs no run loop
void dtq_post(void);    // post that notification (tests; nothing terminates)
double dtq_quit_moment(void);        // main thread: the quit's moment; what was queued after it is never handled
void dtq_hold_quit_moment(int hold); // main thread: 1 holds the moment for the takes of the person's quit, 0 lets go
