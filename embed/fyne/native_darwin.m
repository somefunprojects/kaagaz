// Two reads of the host's NSWindow. Each drains its own autorelease pool:
// Fyne's loop has none around its callbacks.
#import <AppKit/AppKit.h>
#include <stdint.h>

double fyneembed_content_width(uintptr_t win) {
	@autoreleasepool {
		return ((__bridge NSWindow *)(void *)win).contentView.bounds.size.width;
	}
}

int fyneembed_is_key(uintptr_t win) {
	@autoreleasepool {
		return ((__bridge NSWindow *)(void *)win).isKeyWindow ? 1 : 0;
	}
}

#import <Carbon/Carbon.h>
#include <pthread.h>
#include <string.h>

// The UTF-8 of what the key types on the current layout with no modifier
// (dead keys not composed), in buf; its length, or -1 if the layout cannot
// be asked. Main thread only (Text Input Sources asserts it): elsewhere -1.
int fyneembed_layout_char(uint16_t code, char *buf, int n) {
	if (!pthread_main_np()) {
		return -1;
	}
	@autoreleasepool {
		TISInputSourceRef src = TISCopyCurrentKeyboardLayoutInputSource();
		if (src == NULL) {
			return -1;
		}
		CFDataRef data = (CFDataRef)TISGetInputSourceProperty(src, kTISPropertyUnicodeKeyLayoutData);
		if (data == NULL) {
			CFRelease(src);
			return -1;
		}
		const UCKeyboardLayout *layout = (const UCKeyboardLayout *)CFDataGetBytePtr(data);
		UInt32 dead = 0;
		UniChar chars[4];
		UniCharCount len = 0;
		OSStatus st = UCKeyTranslate(layout, code, kUCKeyActionDisplay, 0, LMGetKbdType(),
			kUCKeyTranslateNoDeadKeysBit, &dead, 4, &len, chars);
		CFRelease(src);
		if (st != noErr) {
			return -1;
		}
		NSString *s = [NSString stringWithCharacters:chars length:len];
		const char *u = s.UTF8String;
		int m = u == NULL ? 0 : (int)strlen(u);
		if (m > n) {
			return 0;
		}
		memcpy(buf, u, m);
		return m;
	}
}
